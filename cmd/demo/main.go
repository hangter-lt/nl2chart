// 包 main 实现命令行示例程序：接收自然语言问题，构建 NL2Chart 流水线，
// 并在澄清问答完成后把最终生成的 ECharts 选项以 JSON 形式输出到标准输出。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino-ext/devops"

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
	// 解析 -c 参数，默认读取当前目录下的 config.yaml
	var configPath string
	flag.StringVar(&configPath, "c", "config.yaml", "path to config file (YAML)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: %s -c config.yaml \"自然语言问题\"\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	// 位置参数必须提供一个非空的自然语言问题
	args := flag.Args()
	if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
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
	logs, err := logging.Setup(logging.Options{Dir: cfg.Log.Dir, Level: level, Console: cfg.Log.Console})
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
