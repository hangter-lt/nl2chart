// Package pipeline 将「自然语言 → 图表配置」的完整流程编排为一张 Eino 图。
//
// 数据流如下：to_state（把 Query 转为内部 State）→ clarify（意图澄清，
// 判断请求是否足够清晰）→ 分支（根据 st.Clear 分流）→ 清晰时走
// router（LLM 判断需求复杂度写入 st.Mode、呈现形式写入 st.Present）→ 再按
// mode 分支：sql（简单需求）走 nl2sql（生成 SQL）→ execute（执行查询）；
// python（复杂需求）走 gen_queries（生成取数 SQL）→ fetch_data（执行 SQL
// 并将结果聚合为输入数据）→ gen_analysis（生成纯分析 Python 脚本）→
// sandbox_exec（沙箱执行，结果归一化为 QueryResult）。两路取数完成后按
// st.Present 分流呈现形式：chart 走 option_gen（生成 ECharts 配置，可降级为
// table/raw）→ 输出；table 走 to_table（确定性组装表格）→ 输出；raw 走
// to_raw（提取直接结果）→ 输出。不清晰时走 to_clarification，直接返回澄清
// 问题。
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/compose"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/logging"
	"nl2chart/pipeline/nodes"
	"nl2chart/sandbox"
)

// injectedSourceName 是在兼容注入场景下（直接注入 MetaProvider/Executor 而非
// Registry）为单一数据源注册的名称。仅用于测试桩注入，不构成运行时的默认路由。
const injectedSourceName = "injected"

// Dependencies 携带可选的外部注入组件。当某个字段为 nil 时，会基于 cfg
// 自行构建（数据源未配置时则省略对应组件）。
type Dependencies struct {
	ChatModel       model.BaseChatModel
	Registry        *datasource.Registry     // 多源注册表，优先使用；未注入时按配置或 MetaProvider/Executor 兼容构建
	MetaProvider    datasource.MetaProvider  // 兼容注入：Registry 未注入时用于构造单源注册表
	Executor        datasource.Executor      // 兼容注入：同上
	MetaCache       datasource.MetaCache     // 可选，未注入时基于注册表各源自动构造 MetaCacheSet
	SandboxExecutor sandbox.SandboxExecutor  // 可选，未注入且 sandbox.enabled 时基于配置自动构造
}

// New 基于配置构建并编译整条 NL2Chart 数据流水线，返回可调用的 Eino 图。
func New(ctx context.Context, cfg *config.Config) (compose.Runnable[*Query, *PipelineOutput], error) {
	return NewWithDeps(ctx, cfg, Dependencies{})
}

// NewGraph 构建整条 NL2Chart 数据流水线对应的图（不编译），返回可直接继续接线
// 或通过 Compile 编译为可调用 Runnable 的图实例。
func NewGraph(ctx context.Context, cfg *config.Config) (*compose.Graph[*Query, *PipelineOutput], error) {
	return NewGraphWithDeps(ctx, cfg, Dependencies{})
}

// NewGraphWithDeps 构建数据流水线对应的图（不编译）：deps 中显式传入的组件优先
// 使用，缺失的组件自动基于 cfg 构建（例如未配置 DSN 时不创建数据源，execute 节点
// 将不可用）。返回的图实例可重复 Compile。
func NewGraphWithDeps(ctx context.Context, cfg *config.Config, deps Dependencies) (*compose.Graph[*Query, *PipelineOutput], error) {
	// 构建多源注册表：优先注入的 Registry，其次按配置 datasources 构建，
	// 最后回退到注入的 MetaProvider/Executor 兼容单源场景。
	registry, err := buildRegistry(cfg, deps)
	if err != nil {
		return nil, err
	}

	// 解析元数据缓存：优先使用注入的 MetaCache，否则基于注册表各源构造
	// MetaCacheSet（合并视图，以限定名 <源名>.<库名>.<表名> 呈现）。
	metaCache := deps.MetaCache
	if metaCache == nil {
		metaCache, err = buildMetaCacheSet(ctx, cfg, registry)
		if err != nil {
			return nil, err
		}
	}

	// 依次实例化三个 LLM 节点：意图澄清、自然语言转 SQL、图表配置生成。
	clarify, err := nodes.NewClarify(ctx, cfg, metaCache, deps.ChatModel)
	if err != nil {
		return nil, err
	}
	nl2sql, err := nodes.NewNl2Sql(ctx, cfg, metaCache, deps.ChatModel)
	if err != nil {
		return nil, err
	}
	optionGen, err := nodes.NewOptionGen(ctx, cfg, deps.ChatModel)
	if err != nil {
		return nil, err
	}
	// 数据洞察节点：基于查询结果生成摘要与结构化要点，挂载到图表/表格输出。
	insight, err := nodes.NewInsight(ctx, cfg, deps.ChatModel)
	if err != nil {
		return nil, err
	}

	// 路由节点：LLM 判断需求复杂度（mode ∈ sql/python），替换历史占位透传。
	router, err := nodes.NewRouter(ctx, cfg, metaCache, deps.ChatModel)
	if err != nil {
		return nil, err
	}
	// 查询生成节点：为 python 分支生成沙箱外执行的只读 SELECT SQL。
	genQueries, err := nodes.NewGenQueries(ctx, cfg, metaCache, deps.ChatModel)
	if err != nil {
		return nil, err
	}
	// 分析脚本生成节点：基于查询结果生成可在沙箱内做纯数据分析的 Python 脚本。
	genAnalysis, err := nodes.NewGenAnalysis(ctx, cfg, metaCache, deps.ChatModel)
	if err != nil {
		return nil, err
	}

	// 沙箱执行器解析：显式注入的 SandboxExecutor 优先；未注入且
	// sandbox.enabled 时按配置构建 DockerSandbox；两者皆缺时保持 nil，
	// python 分支运行时返回明确错误（不静默走 sql 分支）。
	var sandboxExec *nodes.SandboxExecNode
	if deps.SandboxExecutor != nil {
		sandboxExec, err = nodes.NewSandboxExec(deps.SandboxExecutor)
		if err != nil {
			return nil, err
		}
	} else if cfg.Sandbox.Enabled {
		sandboxExec, err = nodes.NewSandboxExec(sandbox.NewDockerSandbox(&cfg.Sandbox))
		if err != nil {
			return nil, err
		}
	}

	// 数据源执行：SQL 分支的 execute 节点与 python 分支的 fetch_data 节点
	// 都依赖多源注册表，按查询声明的 data_source 路由到对应源执行。
	if registry.Len() == 0 {
		return nil, errors.New("pipeline: no datasource configured (datasources is empty)")
	}
	var execute *nodes.ExecuteNode
	execute, err = nodes.NewExecute(registry)
	if err != nil {
		return nil, err
	}
	fetchData, err := nodes.NewFetchData(registry)
	if err != nil {
		return nil, fmt.Errorf("pipeline: create fetch_data node: %w", err)
	}

	// to_state：把外部 Query 转换为图内流转使用的 State，并校验请求非空、
	// 拷贝多轮对话历史。
	toState := compose.InvokableLambda(func(ctx context.Context, q *Query) (*nodes.State, error) {
		if q == nil || strings.TrimSpace(q.NL) == "" {
			return nil, errors.New("pipeline: query.nl is empty")
		}
		history := make([]nodes.QA, 0, len(q.History))
		for _, qa := range q.History {
			history = append(history, nodes.QA{Question: qa.Question, Answer: qa.Answer})
		}
		slog.InfoContext(ctx, "session request",
			slog.String("category", logging.CategorySession),
			slog.String("node", "to_state"),
			slog.String("nl", q.NL),
			slog.Int("history", len(q.History)),
		)
		return &nodes.State{NL: q.NL, History: history}, nil
	})

	// clarify：调用 LLM 判断意图是否清晰，并把数据库元数据补充进 State。
	clarifyLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if _, err := clarify.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session clarify",
			slog.String("category", logging.CategorySession),
			slog.String("node", "clarify"),
			slog.Bool("clear", st.Clear),
			slog.Any("questions", st.Questions),
		)
		return st, nil
	})

	// router：由 LLM 判断请求复杂度并把 mode（sql/python）写入 State，
	// 供后续分支按 mode 分流到 SQL 查询链路或 Python 沙箱链路。
	routerLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if _, err := router.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session router",
			slog.String("category", logging.CategorySession),
			slog.String("node", "router"),
			slog.String("mode", st.Mode),
			slog.String("reason", st.Reason),
		)
		return st, nil
	})

	// 分流条件一：意图清晰（st.Clear）走 router 主链路，否则走
	// to_clarification 直接向用户返回澄清问题。
	branch := compose.NewGraphBranch(func(ctx context.Context, st *nodes.State) (string, error) {
		if st.Clear {
			return "router", nil
		}
		return "to_clarification", nil
	}, map[string]bool{"router": true, "to_clarification": true})

	// 分流条件二：router 按 st.Mode 分流——python 走 gen_queries 沙箱链路，
	// 其余（含空与 sql）走 nl2sql 现有链路。
	routerBranch := compose.NewGraphBranch(func(ctx context.Context, st *nodes.State) (string, error) {
		if st.Mode == nodes.ModePython {
			return "gen_queries", nil
		}
		return "nl2sql", nil
	}, map[string]bool{"gen_queries": true, "nl2sql": true})

	// 分流条件三：取数完成后按 st.Present 分流呈现形式——chart 走 option_gen
	// （LLM 生成图表配置，可降级），table/raw 走确定性组装节点（零 LLM 调用）。
	// 工厂函数供 execute 与 sandbox_exec 两处挂载同一逻辑的分支。
	newPresentBranch := func() *compose.GraphBranch {
		return compose.NewGraphBranch(func(ctx context.Context, st *nodes.State) (string, error) {
			switch st.Present {
			case nodes.PresentTable:
				return "to_table", nil
			case nodes.PresentRaw:
				return "to_raw", nil
			default:
				return "option_gen", nil
			}
		}, map[string]bool{"option_gen": true, "to_table": true, "to_raw": true})
	}

	// 澄清出口：把 clarify 产出的问题列表包装为澄清类型的输出。
	toClarification := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*PipelineOutput, error) {
		slog.InfoContext(ctx, "session clarification",
			slog.String("category", logging.CategorySession),
			slog.String("node", "to_clarification"),
			slog.Any("questions", st.Questions),
		)
		return &PipelineOutput{Kind: OutputClarification, Questions: st.Questions}, nil
	})

	// nl2sql：基于数据库元数据与用户请求生成 SQL 及其解释。
	nl2sqlLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if _, err := nl2sql.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session nl2sql",
			slog.String("category", logging.CategorySession),
			slog.String("node", "nl2sql"),
			slog.String("data_source", st.SQL.DataSource),
			slog.String("sql", st.SQL.SQL),
			slog.Int("attempts", st.SqlAttempts),
		)
		return st, nil
	})

	// execute：执行 SQL 并回填查询结果；数据源未配置时返回明确错误。
	executeLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if execute == nil {
			return nil, errors.New("pipeline: datasource is not configured (datasource.dsn is empty); cannot execute SQL")
		}
		if _, err := execute.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session execute",
			slog.String("category", logging.CategorySession),
			slog.String("node", "execute"),
			slog.Int("rows", len(st.Result.Rows)),
			slog.Int64("total_count", st.Result.TotalCount),
			slog.Bool("truncated", st.Result.Truncated),
		)
		return st, nil
	})

	// gen_queries：为 python 分支生成一到多条只读 SELECT SQL，供 fetch_data
	// 预取输入数据。
	genQueriesLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if _, err := genQueries.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session gen_queries",
			slog.String("category", logging.CategorySession),
			slog.String("node", "gen_queries"),
			slog.String("script_reason", st.ScriptReason),
			slog.Int("attempts", st.ScriptAttempts),
			slog.Int("queries", len(st.ScriptQueries)),
		)
		return st, nil
	})

	// fetch_data：执行 gen_queries 生成的只读 SQL，将多结果集聚合为 JSON 后
	// 写入 State.ScriptInputData，供 gen_analysis 生成脚本时使用。
	fetchDataLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if _, err := fetchData.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session fetch_data",
			slog.String("category", logging.CategorySession),
			slog.String("node", "fetch_data"),
			slog.Int("queries", len(st.ScriptQueries)),
			slog.Int("data_bytes", len(st.ScriptInputData)),
		)
		return st, nil
	})

	// gen_analysis：基于用户请求与 fetch_data 预取的查询结果，生成可在沙箱内
	// 做纯数据分析的 Python 脚本。
	genAnalysisLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if _, err := genAnalysis.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session gen_analysis",
			slog.String("category", logging.CategorySession),
			slog.String("node", "gen_analysis"),
			slog.String("script_reason", st.ScriptReason),
			slog.Int("attempts", st.ScriptAttempts),
		)
		return st, nil
	})

	// sandbox_exec：在沙箱中执行生成的脚本并把结果归一化为 QueryResult。
	// 沙箱未配置（执行器缺失或 sandbox.docker_image 为空）时返回明确错误，
	// 不静默走 sql 分支。
	sandboxExecLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		if sandboxExec == nil || cfg.Sandbox.DockerImage == "" {
			return nil, errors.New("python 沙箱未配置（sandbox.docker_image 为空或 sandbox.enabled=false）")
		}
		if _, err := sandboxExec.Invoke(ctx, st); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "session sandbox_exec",
			slog.String("category", logging.CategorySession),
			slog.String("node", "sandbox_exec"),
			slog.String("script_file", st.ScriptFile),
			slog.Int("rows", len(st.Result.Rows)),
			slog.Int64("total_count", st.Result.TotalCount),
		)
		return st, nil
	})

	// option_gen：根据查询结果判断呈现形式——适合可视化时生成 ECharts 配置
	// 并包装为选项输出；不适合时（table/raw）确定性组装对应输出。
	optionGenLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*PipelineOutput, error) {
		res, err := optionGen.Invoke(ctx, st)
		if err != nil {
			return nil, err
		}
		switch res.Display {
		case nodes.PresentTable:
			slog.InfoContext(ctx, "session output",
				slog.String("category", logging.CategorySession),
				slog.String("node", "option_gen"),
				slog.String("kind", string(OutputTable)),
				slog.String("nl", st.NL),
				slog.Int("rows", len(st.Result.Rows)),
			)
			return attachInsight(ctx, insight, st, &PipelineOutput{Kind: OutputTable, Table: buildTableData(st.Result)}), nil
		case nodes.PresentRaw:
			slog.InfoContext(ctx, "session output",
				slog.String("category", logging.CategorySession),
				slog.String("node", "option_gen"),
				slog.String("kind", string(OutputRaw)),
				slog.String("nl", st.NL),
			)
			return &PipelineOutput{Kind: OutputRaw, Raw: buildRaw(st.Result)}, nil
		default:
			slog.InfoContext(ctx, "session output",
				slog.String("category", logging.CategorySession),
				slog.String("node", "option_gen"),
				slog.String("kind", string(OutputOption)),
				slog.String("nl", st.NL),
				slog.String("type", fmt.Sprintf("%v", (*res.Option)["type"])),
				slog.Any("title", (*res.Option)["title"]),
			)
			return attachInsight(ctx, insight, st, &PipelineOutput{Kind: OutputOption, Option: res.Option}), nil
		}
	})

	// to_table：把查询结果确定性组装为表格输出（零 LLM 调用）。
	toTableLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*PipelineOutput, error) {
		slog.InfoContext(ctx, "session output",
			slog.String("category", logging.CategorySession),
			slog.String("node", "to_table"),
			slog.String("kind", string(OutputTable)),
			slog.String("nl", st.NL),
			slog.Int("rows", len(st.Result.Rows)),
		)
		return attachInsight(ctx, insight, st, &PipelineOutput{Kind: OutputTable, Table: buildTableData(st.Result)}), nil
	})

	// to_raw：把查询结果提取为直接结果输出（零 LLM 调用）。
	toRawLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*PipelineOutput, error) {
		slog.InfoContext(ctx, "session output",
			slog.String("category", logging.CategorySession),
			slog.String("node", "to_raw"),
			slog.String("kind", string(OutputRaw)),
			slog.String("nl", st.NL),
		)
		return &PipelineOutput{Kind: OutputRaw, Raw: buildRaw(st.Result)}, nil
	})

	// 新建一张以 Query 为输入、PipelineOutput 为输出的有向图，并注册全部节点。
	g := compose.NewGraph[*Query, *PipelineOutput]()

	for _, node := range []struct {
		key  string
		node *compose.Lambda
	}{
		{key: "to_state", node: toState},
		{key: "clarify", node: clarifyLambda},
		{key: "router", node: routerLambda},
		{key: "gen_queries", node: genQueriesLambda},
		{key: "fetch_data", node: fetchDataLambda},
		{key: "gen_analysis", node: genAnalysisLambda},
		{key: "sandbox_exec", node: sandboxExecLambda},
		{key: "nl2sql", node: nl2sqlLambda},
		{key: "execute", node: executeLambda},
		{key: "option_gen", node: optionGenLambda},
		{key: "to_table", node: toTableLambda},
		{key: "to_raw", node: toRawLambda},
		{key: "to_clarification", node: toClarification},
	} {
		if err := g.AddLambdaNode(node.key, node.node, compose.WithNodeName(node.key)); err != nil {
			return nil, fmt.Errorf("pipeline: add node %s: %w", node.key, err)
		}
	}

	// 连接各节点：主链路 START→to_state→clarify，再经 clarify 上的分支按
	// 意图清晰度分流；清晰时走 router，不清晰时走 to_clarification→END。
	// router 再按 mode 分流：sql 走 nl2sql→execute→option_gen→END（现有链路
	// 不变），python 走 gen_queries→fetch_data→gen_analysis→sandbox_exec→
	// option_gen→END，两路汇合到 option_gen。
	if err := g.AddEdge(compose.START, "to_state"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge START->to_state: %w", err)
	}
	if err := g.AddEdge("to_state", "clarify"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge to_state->clarify: %w", err)
	}
	if err := g.AddBranch("clarify", branch); err != nil {
		return nil, fmt.Errorf("pipeline: add branch from clarify: %w", err)
	}
	if err := g.AddBranch("router", routerBranch); err != nil {
		return nil, fmt.Errorf("pipeline: add branch from router: %w", err)
	}
	if err := g.AddEdge("gen_queries", "fetch_data"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge gen_queries->fetch_data: %w", err)
	}
	if err := g.AddEdge("fetch_data", "gen_analysis"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge fetch_data->gen_analysis: %w", err)
	}
	if err := g.AddEdge("gen_analysis", "sandbox_exec"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge gen_analysis->sandbox_exec: %w", err)
	}
	if err := g.AddEdge("nl2sql", "execute"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge nl2sql->execute: %w", err)
	}
	// execute 之后按呈现形式分流：chart→option_gen，table→to_table，raw→to_raw。
	if err := g.AddBranch("execute", newPresentBranch()); err != nil {
		return nil, fmt.Errorf("pipeline: add branch from execute: %w", err)
	}
	// sandbox_exec 之后按呈现形式分流（python 分支同样支持 table/raw 输出）。
	if err := g.AddBranch("sandbox_exec", newPresentBranch()); err != nil {
		return nil, fmt.Errorf("pipeline: add branch from sandbox_exec: %w", err)
	}
	if err := g.AddEdge("option_gen", compose.END); err != nil {
		return nil, fmt.Errorf("pipeline: add edge option_gen->END: %w", err)
	}
	if err := g.AddEdge("to_table", compose.END); err != nil {
		return nil, fmt.Errorf("pipeline: add edge to_table->END: %w", err)
	}
	if err := g.AddEdge("to_raw", compose.END); err != nil {
		return nil, fmt.Errorf("pipeline: add edge to_raw->END: %w", err)
	}
	if err := g.AddEdge("to_clarification", compose.END); err != nil {
		return nil, fmt.Errorf("pipeline: add edge to_clarification->END: %w", err)
	}

	// 图接线完成，交由调用方决定何时 Compile；同一图实例可重复 Compile。
	return g, nil
}

// NewWithDeps 构建并编译数据流水线：deps 中显式传入的组件优先使用，缺失的组件
// 自动基于 cfg 构建（例如未配置 DSN 时不创建数据源，execute 节点将不可用）。
func NewWithDeps(ctx context.Context, cfg *config.Config, deps Dependencies) (compose.Runnable[*Query, *PipelineOutput], error) {
	g, err := NewGraphWithDeps(ctx, cfg, deps)
	if err != nil {
		return nil, err
	}
	// 编译为可运行的 Runnable，此后可通过 Invoke 调用整条流水线。
	r, err := g.Compile(ctx, compose.WithGraphName("nl2chart"))
	if err != nil {
		return nil, fmt.Errorf("pipeline: compile graph: %w", err)
	}
	return r, nil
}

// attachInsight 为图表/表格输出附加数据洞察：调用 InsightNode 生成摘要与
// 结构化要点并挂载到 out.Insight。节点为 nil 或生成失败时降级——仅记录
// 警告日志、保持 out 不变，不阻断主链路输出。raw 与 clarification 出口
// 不调用本函数。
func attachInsight(ctx context.Context, n *nodes.InsightNode, st *nodes.State, out *PipelineOutput) *PipelineOutput {
	if n == nil || out == nil || st == nil {
		return out
	}
	ins, err := n.Invoke(ctx, st)
	if err != nil {
		slog.WarnContext(ctx, "session insight degraded",
			slog.String("category", logging.CategorySession),
			slog.String("node", "insight"),
			slog.String("error", err.Error()),
		)
		return out
	}
	out.Insight = ins
	return out
}

// buildRegistry 构建多源注册表。优先级：
//  1. 注入的 deps.Registry 直接使用；
//  2. 按 cfg.Datasources 逐个构造（NewSource 支持 mysql/postgres/clickhouse）；
//  3. 兼容注入：同时提供 MetaProvider/Executor 时，包装为单源注册表（测试桩）。
func buildRegistry(cfg *config.Config, deps Dependencies) (*datasource.Registry, error) {
	if deps.Registry != nil {
		return deps.Registry, nil
	}
	if deps.MetaProvider != nil && deps.Executor != nil {
		registry := datasource.NewRegistry()
		if err := registry.Add(&datasource.Source{
			Name: injectedSourceName,
			Type: config.TypeMySQL,
			Meta: deps.MetaProvider,
			Exec: deps.Executor,
		}); err != nil {
			return nil, fmt.Errorf("pipeline: register injected datasource: %w", err)
		}
		return registry, nil
	}
	registry := datasource.NewRegistry()
	for i := range cfg.Datasources {
		src, err := datasource.NewSource(&cfg.Datasources[i], cfg.Environment)
		if err != nil {
			return nil, fmt.Errorf("pipeline: create datasource: %w", err)
		}
		if err := registry.Add(src); err != nil {
			return nil, fmt.Errorf("pipeline: register datasource: %w", err)
		}
	}
	if registry.Len() == 0 {
		return nil, errors.New("pipeline: no datasource configured (datasources is empty)")
	}
	return registry, nil
}

// buildMetaCacheSet 基于注册表各源构造 MetaCacheSet（合并视图），每个源子缓存
// 文件按 <dir>/<源名>-<schema>.json 隔离命名，避免多源同库冲突。
func buildMetaCacheSet(ctx context.Context, cfg *config.Config, registry *datasource.Registry) (*datasource.MetaCacheSet, error) {
	// 确定采样配置。SampleCategories 为 *bool：nil 表示默认（true），显式 false 关闭。
	sampleEnabled := true
	if cfg.MetaCache.SampleCategories != nil {
		sampleEnabled = *cfg.MetaCache.SampleCategories
	}
	maxSampleValues := cfg.MetaCache.MaxSampleValues
	if maxSampleValues <= 0 {
		maxSampleValues = config.DefaultMaxSampleValues
	}

	// 构造表描述生成器（使用独立的纯文本模式 ChatModel，
	// 不要复用主链路的 JSON 模式模型，否则会触发 DeepSeek API
	// 对 JSON 模式下 prompt 必须包含 "json" 关键字的限制而返回 400）。
	var enricher datasource.TableEnricher
	enricherInstance, err := nodes.NewTableEnricher(ctx, cfg)
	if err != nil {
		slog.WarnContext(ctx, "pipeline: create table enricher failed, continuing without descriptions",
			slog.Any("err", err))
	} else {
		enricher = enricherInstance
	}

	caches := make(map[string]datasource.MetaCache, registry.Len())
	for _, name := range registry.Names() {
		src := registry.Get(name)
		schema := src.Schema
		if schema == "" {
			schema = "default"
		}
		mc, err := datasource.NewMetaCache(src.Meta, cfg.MetaCache.Dir, name, schema,
			datasource.WithWhitelist(src.Whitelist),
			datasource.WithCategorySampling(sampleEnabled, maxSampleValues),
			datasource.WithTableEnricher(enricher),
		)
		if err != nil {
			return nil, fmt.Errorf("pipeline: create meta cache for source %q: %w", name, err)
		}
		caches[name] = mc
	}
	return datasource.NewMetaCacheSet(caches), nil
}
