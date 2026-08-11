// Package pipeline 将「自然语言 → 图表配置」的完整流程编排为一张 Eino 图。
//
// 数据流如下：to_state（把 Query 转为内部 State）→ clarify（意图澄清，
// 判断请求是否足够清晰）→ 分支（根据 st.Clear 分流）→ 清晰时走
// router → nl2sql（生成 SQL）→ execute（执行查询）→ option_gen
// （生成 ECharts 配置）→ 输出；不清晰时走 to_clarification，直接返回
// 澄清问题。其中 router 为占位节点，为后续接入 Docker 沙箱执行路由
// 预留扩展点。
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
)

// Dependencies 携带可选的外部注入组件。当某个字段为 nil 时，会基于 cfg
// 自行构建（数据源未配置时则省略对应组件）。
type Dependencies struct {
	ChatModel    model.BaseChatModel
	MetaProvider datasource.MetaProvider
	Executor     datasource.Executor
	MetaCache    datasource.MetaCache // 可选，未注入时基于 MetaProvider 自动构造
}

// New 基于配置构建并编译整条 NL2Chart 数据流水线，返回可调用的 Eino 图。
func New(ctx context.Context, cfg *config.Config) (compose.Runnable[*Query, *PipelineOutput], error) {
	return NewWithDeps(ctx, cfg, Dependencies{})
}

// NewWithDeps 构建数据流水线：deps 中显式传入的组件优先使用，缺失的组件
// 自动基于 cfg 构建（例如未配置 DSN 时不创建数据源，execute 节点将不可用）。
func NewWithDeps(ctx context.Context, cfg *config.Config, deps Dependencies) (compose.Runnable[*Query, *PipelineOutput], error) {
	meta := deps.MetaProvider
	exec := deps.Executor
	// 元数据提供者或执行器缺失时，按配置补全（默认从 MySQL 数据源构建）。
	if meta == nil || exec == nil {
		builtMeta, builtExec, err := buildDataAccess(cfg)
		if err != nil {
			return nil, err
		}
		if meta == nil {
			meta = builtMeta
		}
		if exec == nil {
			exec = builtExec
		}
	}

	// 解析元数据缓存：优先使用注入的 MetaCache，否则基于 MetaProvider 构造。
	metaCache := deps.MetaCache
	if metaCache == nil {
		// 从 MetaProvider 构造 MetaCache，需要 schema 名用于缓存文件命名。
		schema := ""
		if m, ok := meta.(*datasource.MySQL); ok {
			schema = m.Schema()
		}
		if schema == "" {
			schema = "default"
		}
		// 确定采样配置。SampleCategories 为 *bool：nil 表示默认（true），显式 false 关闭。
		sampleEnabled := true
		if cfg.Datasource.MetaCache.SampleCategories != nil {
			sampleEnabled = *cfg.Datasource.MetaCache.SampleCategories
		}
		maxSampleValues := cfg.Datasource.MetaCache.MaxSampleValues
		if maxSampleValues <= 0 {
			maxSampleValues = 20
		}
		// 构造表描述生成器（使用独立的纯文本模式 ChatModel，
		// 不要复用主链路的 JSON 模式模型，否则会触发 DeepSeek API
		// 对 JSON 模式下 prompt 必须包含 "json" 关键字的限制而返回 400）。
		var enricher datasource.TableEnricher
		enricherInstance, err := nodes.NewTableEnricher(ctx, cfg)
		if err != nil {
			slog.Warn("pipeline: create table enricher failed, continuing without descriptions",
				slog.Any("err", err))
		} else {
			enricher = enricherInstance
		}
		mc, err := datasource.NewMetaCache(meta, cfg.Datasource.MetaCache.Dir, schema,
			datasource.WithCategorySampling(sampleEnabled, maxSampleValues),
			datasource.WithTableEnricher(enricher),
		)
		if err != nil {
			return nil, fmt.Errorf("pipeline: create meta cache: %w", err)
		}
		metaCache = mc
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

	// 数据源执行器可选：未配置时 execute 保持为 nil，运行时返回明确错误。
	var execute *nodes.ExecuteNode
	if exec != nil {
		execute, err = nodes.NewExecute(exec)
		if err != nil {
			return nil, err
		}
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
		slog.Info("session request",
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
		slog.Info("session clarify",
			slog.String("category", logging.CategorySession),
			slog.String("node", "clarify"),
			slog.Bool("clear", st.Clear),
			slog.Any("questions", st.Questions),
		)
		return st, nil
	})

	// router：占位节点，目前原样透传 State；为后续接入 Docker 沙箱，
	// 由路由策略决定 SQL 在哪个执行环境运行预留扩展点。
	routerLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
		return st, nil
	})

	// 分流条件：意图清晰（st.Clear）走 router→nl2sql 主链路，
	// 否则走 to_clarification 直接向用户返回澄清问题。
	branch := compose.NewGraphBranch(func(ctx context.Context, st *nodes.State) (string, error) {
		if st.Clear {
			return "router", nil
		}
		return "to_clarification", nil
	}, map[string]bool{"router": true, "to_clarification": true})

	// 澄清出口：把 clarify 产出的问题列表包装为澄清类型的输出。
	toClarification := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*PipelineOutput, error) {
		slog.Info("session clarification",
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
		slog.Info("session nl2sql",
			slog.String("category", logging.CategorySession),
			slog.String("node", "nl2sql"),
			slog.String("sql", st.SQL),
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
		slog.Info("session execute",
			slog.String("category", logging.CategorySession),
			slog.String("node", "execute"),
			slog.Int("rows", len(st.Result.Rows)),
			slog.Int64("total_count", st.Result.TotalCount),
			slog.Bool("truncated", st.Result.Truncated),
		)
		return st, nil
	})

	// option_gen：根据查询结果生成 ECharts 配置，并包装为选项类型的输出。
	optionGenLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*PipelineOutput, error) {
		opt, err := optionGen.Invoke(ctx, st)
		if err != nil {
			return nil, err
		}
		slog.Info("session output",
			slog.String("category", logging.CategorySession),
			slog.String("node", "option_gen"),
			slog.String("kind", string(OutputOption)),
			slog.String("nl", st.NL),
			slog.String("type", fmt.Sprintf("%v", (*opt)["type"])),
			slog.Any("title", (*opt)["title"]),
		)
		return &PipelineOutput{Kind: OutputOption, Option: opt}, nil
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
		{key: "nl2sql", node: nl2sqlLambda},
		{key: "execute", node: executeLambda},
		{key: "option_gen", node: optionGenLambda},
		{key: "to_clarification", node: toClarification},
	} {
		if err := g.AddLambdaNode(node.key, node.node, compose.WithNodeName(node.key)); err != nil {
			return nil, fmt.Errorf("pipeline: add node %s: %w", node.key, err)
		}
	}

	// 连接各节点：主链路 START→to_state→clarify，再经 clarify 上的分支按
	// 意图清晰度分流；清晰时走 router→nl2sql→execute→option_gen→END，
	// 不清晰时走 to_clarification→END。
	if err := g.AddEdge(compose.START, "to_state"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge START->to_state: %w", err)
	}
	if err := g.AddEdge("to_state", "clarify"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge to_state->clarify: %w", err)
	}
	if err := g.AddBranch("clarify", branch); err != nil {
		return nil, fmt.Errorf("pipeline: add branch from clarify: %w", err)
	}
	if err := g.AddEdge("router", "nl2sql"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge router->nl2sql: %w", err)
	}
	if err := g.AddEdge("nl2sql", "execute"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge nl2sql->execute: %w", err)
	}
	if err := g.AddEdge("execute", "option_gen"); err != nil {
		return nil, fmt.Errorf("pipeline: add edge execute->option_gen: %w", err)
	}
	if err := g.AddEdge("option_gen", compose.END); err != nil {
		return nil, fmt.Errorf("pipeline: add edge option_gen->END: %w", err)
	}
	if err := g.AddEdge("to_clarification", compose.END); err != nil {
		return nil, fmt.Errorf("pipeline: add edge to_clarification->END: %w", err)
	}

	// 编译为可运行的 Runnable，此后可通过 Invoke 调用整条流水线。
	r, err := g.Compile(ctx, compose.WithGraphName("nl2chart"))
	if err != nil {
		return nil, fmt.Errorf("pipeline: compile graph: %w", err)
	}
	return r, nil
}

// buildDataAccess 按配置构建数据访问层：配置了 DSN 时创建 MySQL 数据源
// （同时充当元数据提供者与执行器），否则返回空元数据提供者且不提供执行器。
func buildDataAccess(cfg *config.Config) (datasource.MetaProvider, datasource.Executor, error) {
	if cfg.Datasource.DSN != "" {
		m, err := datasource.NewMySQL(&cfg.Datasource)
		if err != nil {
			return nil, nil, fmt.Errorf("pipeline: create mysql datasource: %w", err)
		}
		return m, m, nil
	}
	return noopMetaProvider{}, nil, nil
}

// noopMetaProvider 是未配置数据源时的空元数据提供者，始终返回空表列表。
type noopMetaProvider struct{}

func (noopMetaProvider) GetTables(ctx context.Context) ([]*datasource.TableMeta, error) {
	return []*datasource.TableMeta{}, nil
}
