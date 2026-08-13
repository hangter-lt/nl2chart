// 包 main 实现命令行示例程序：接收自然语言问题，构建 NL2Chart 流水线，
// 并在澄清问答完成后把最终生成的 ECharts 选项以 JSON 形式输出到标准输出。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cloudwego/eino-ext/devops"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"nl2chart/agent"
	"nl2chart/config"
	"nl2chart/logging"
	"nl2chart/pipeline"
)

// main 是命令行入口，整体流程：
//  1. 参数解析：-c 指定配置文件，位置参数为自然语言问题；
//  2. 加载配置，并构建 pipeline（内部各节点如 SQL 生成、图表选项生成均带 withRetry 重试）；
//  3. 澄清交互循环：输出问题 → 读 stdin 回答 → 追加 Query.History → 重新执行；
//  4. 直到得到最终结果（非澄清），以 JSON 打印输出。
func main() {
	// 解析 -c 参数，默认读取当前目录下的 config.yaml；-agent 开启多轮对话 REPL 模式
	var configPath string
	flag.StringVar(&configPath, "c", "config.yaml", "path to config file (YAML)")
	var agentMode bool
	flag.BoolVar(&agentMode, "agent", false, "run in conversational agent mode (REPL)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: %s -c config.yaml [-agent] [\"自然语言问题\"]\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	// 位置参数必须提供一个非空的自然语言问题（仅非 agent 模式强制，REPL 从 stdin 读取）
	args := flag.Args()
	if !agentMode && (len(args) < 1 || strings.TrimSpace(args[0]) == "") {
		flag.Usage()
		os.Exit(2)
	}

	// 加载配置文件
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}

	// 初始化分类日志（llm/sql/session 各一个文件 + all 汇总），并设为全局
	// 默认记录器，使各节点内部与回调日志统一落入文件。
	level, err := logging.ParseLevel(cfg.Log.Level)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse log level: %v\n", err)
		os.Exit(1)
	}
	logs, err := logging.Setup(logging.Options{Dir: cfg.Log.Dir, Level: level})
	if err != nil {
		fmt.Fprintf(os.Stderr, "setup logging: %v\n", err)
		os.Exit(1)
	}
	defer logs.Close()
	slog.SetDefault(logs.Logger)

	// 整个会话（含澄清问答）共享一个超时上下文
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// Eino Dev 可视化调试：必须要在 pipeline.New（内部触发图编译）之前
	// 启动调试服务，编译后的 Graph 会被自动注册，供 Eino Dev 插件连接调试。
	devopsAddr := ""
	if cfg.Debug.Devops.Enable {
		if err := devops.Init(context.Background(),
			devops.WithDevServerIP(cfg.Debug.Devops.IP),
			devops.WithDevServerPort(cfg.Debug.Devops.Port)); err != nil {
			fmt.Fprintf(os.Stderr, "init eino devops server: %v\n", err)
			os.Exit(1)
		}
		devopsAddr = cfg.Debug.Devops.IP + ":" + cfg.Debug.Devops.Port
	}

	// Agent 交互模式：基于配置构建 ChatModelAgent，以 REPL 多轮对话方式运行。
	// 图编译发生在首次工具调用时（仍在 devops.Init 启动之后），调试注册不受影响。
	if agentMode {
		ag, err := agent.New(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "build agent: %v\n", err)
			os.Exit(1)
		}
		runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: ag})
		fmt.Fprintln(os.Stderr, "NL2Chart Agent 对话模式：输入 exit 或 quit 退出")

		reader := bufio.NewReader(os.Stdin)
		// 维护完整会话消息历史：每轮把用户输入追加为 user 消息，并把 agent
		// 输出的助手消息与工具结果一并累积，下一轮携带全部历史重新执行，
		// 保证澄清等跨轮场景下 agent 能看到完整上下文。
		var allMessages []*schema.Message
		for {
			fmt.Print("> ")
			line, err := reader.ReadString('\n')
			if errors.Is(err, io.EOF) {
				fmt.Println()
				break
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "read input: %v\n", err)
				break
			}
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if line == "exit" || line == "quit" {
				break
			}

			// 追加本轮用户消息，携带完整历史执行一轮对话
			allMessages = append(allMessages, schema.UserMessage(line))
			iter := runner.Run(ctx, allMessages)
			for {
				ev, ok := iter.Next()
				if !ok {
					break
				}
				if ev.Err != nil {
					fmt.Fprintf(os.Stderr, "agent error: %v\n", ev.Err)
					break
				}
				if ev.Output == nil || ev.Output.MessageOutput == nil ||
					ev.Output.MessageOutput.Message == nil {
					continue
				}
				msg := ev.Output.MessageOutput.Message
				// 收集助手消息与工具结果，作为下一轮的对话上下文
				if ev.Output.MessageOutput.Role == schema.Assistant || ev.Output.MessageOutput.Role == schema.Tool {
					allMessages = append(allMessages, msg)
				}
				// 只打印助手的最终文本
				if ev.Output.MessageOutput.Role == schema.Assistant &&
					strings.TrimSpace(msg.Content) != "" {
					fmt.Println(msg.Content)
				}
			}
		}

		// Eino Dev 调试模式下保持进程存活，供 IDE 插件连接调试已注册的 Graph
		if devopsAddr != "" {
			waitForInterrupt()
		}
		return
	}

	// 依据配置构建 pipeline
	runnable, err := pipeline.New(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "build pipeline: %v\n", err)
		os.Exit(1)
	}

	// 初始问题；后续澄清回答会不断追加到 History 中
	query := &pipeline.Query{NL: args[0]}
	reader := bufio.NewReader(os.Stdin)

	// 可选回调日志，便于观察各节点执行过程
	invokeOpts := make([]compose.Option, 0, 1)
	if cfg.Debug.EnableCallback {
		invokeOpts = append(invokeOpts, compose.WithCallbacks(pipeline.NewCallbackLogger(nil)))
	}

	for {
		// 执行一次流水线，得到本轮输出
		out, err := runnable.Invoke(ctx, query, invokeOpts...)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invoke pipeline: %v\n", err)
			os.Exit(1)
		}

		// 非澄清结果即为最终输出，序列化为 JSON 打印
		if out.Kind != pipeline.OutputClarification {
			b, err := json.MarshalIndent(out, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "marshal output: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(b))
			break
		}

		// 澄清交互：逐条输出问题、读取 stdin 回答，追加到 History 后重跑
		for _, q := range out.Questions {
			fmt.Printf("%s\n> ", q)
			answer, err := reader.ReadString('\n')
			if err != nil {
				fmt.Fprintf(os.Stderr, "read answer: %v\n", err)
				os.Exit(1)
			}
			query.History = append(query.History, pipeline.QA{
				Question: q,
				Answer:   strings.TrimSpace(answer),
			})
		}
	}

	// Eino Dev 调试模式下保持进程存活，供 IDE 插件连接调试已注册的 Graph
	if devopsAddr != "" {
		fmt.Fprintf(os.Stderr, "[devops] eino dev server listening on http://%s, press Ctrl+C to exit\n", devopsAddr)
		waitForInterrupt()
	}
}

// waitForInterrupt 阻塞直到收到中断/终止信号，用于 Eino Dev 调试模式下
// 保持主进程存活，使调试服务与已注册的 Graph 持续可用。
func waitForInterrupt() {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	<-sigs
}
