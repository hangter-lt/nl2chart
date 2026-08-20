package nodes

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	modelpkg "nl2chart/model"
)

// tableEnrichSystemPrompt 是表描述生成器的系统提示。
const tableEnrichSystemPrompt = `你是数据库分析专家。请根据提供的表结构信息，生成一段简洁的表描述（2-3句话），帮助 AI agent 理解这张表的用途、存储的内容和关键字段。

要求：
- 用中文描述，2-3句话
- 说明表存储什么数据、主要用途
- 提及关键字段（主键、分类字段、指标字段）
- 不要列举所有字段，只提关键的
- 不要使用 markdown 格式，输出纯文本`

// llmTableEnricher 实现 datasource.TableEnricher 接口，
// 调用 LLM 为每张表生成适合 agent 理解的自然语言描述。
type llmTableEnricher struct {
	cm  model.BaseChatModel
	cfg *config.Config
}

// NewTableEnricher 创建 LLM 表描述生成器。
//
// chatModel 参数仅作为测试桩使用（例如单元测试传入 fakeChatModel）。
// 生产场景下应传 nil，此时内部会使用 ModeText 模式独立创建 ChatModel：
// 因为主链路（clarify/nl2sql/option_gen）的模型默认是 ModeJSON，
// response_format=json_object 会要求 prompt 中包含 "json" 关键字，
// 而表描述生成需要纯文本输出，不满足该限制会触发 DeepSeek API 返回 400。
func NewTableEnricher(ctx context.Context, cfg *config.Config, chatModel ...model.BaseChatModel) (*llmTableEnricher, error) {
	var cm model.BaseChatModel
	var err error
	if len(chatModel) > 0 && chatModel[0] != nil {
		// 显式注入非 nil 模型：直接使用（单元测试桩场景）
		cm = chatModel[0]
	} else {
		// 默认路径：创建纯文本模式的模型，避免 JSON 模式的 "json" 关键字限制
		cm, err = modelpkg.NewWithMode(ctx, &cfg.Model, modelpkg.ModeText)
		if err != nil {
			return nil, fmt.Errorf("table enricher: create text-mode chat model: %w", err)
		}
	}
	return &llmTableEnricher{cm: cm, cfg: cfg}, nil
}

// EnrichTables 为 Description 为空的表并行生成 LLM 描述。
// 已有描述的表跳过；单张表生成失败只记录警告不阻塞整体。
func (e *llmTableEnricher) EnrichTables(ctx context.Context, tables []*datasource.TableMeta) error {
	// 筛选需要生成描述的表
	var pending []*datasource.TableMeta
	for _, t := range tables {
		if t.Description == "" {
			pending = append(pending, t)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	slog.InfoContext(ctx, "table enricher: generating descriptions",
		slog.Int("tables", len(pending)))

	// 并行生成，限制并发度为 3
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	var mu sync.Mutex
	var firstErr error

	for _, t := range pending {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func(table *datasource.TableMeta) {
			defer wg.Done()
			defer func() { <-sem }()

			desc, err := e.generateDescription(ctx, table)
			if err != nil {
				slog.WarnContext(ctx, "table enricher: generate description failed",
					slog.String("table", table.Schema+"."+table.Name),
					slog.Any("err", err))
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return
			}
			table.Description = desc
		}(t)
	}
	wg.Wait()

	// 返回第一个错误（如果有），但不阻塞——调用方只 log warning
	return firstErr
}

// generateDescription 调用 LLM 为单张表生成描述文本。
func (e *llmTableEnricher) generateDescription(ctx context.Context, t *datasource.TableMeta) (string, error) {
	// 构造表结构摘要（复用 formatMetadata 格式化单张表）
	schemaText := formatMetadata([]*datasource.TableMeta{t})

	messages := []*schema.Message{
		schema.SystemMessage(tableEnrichSystemPrompt),
		schema.UserMessage("请为以下表生成描述：\n\n" + schemaText),
	}

	// 带超时调用 LLM（使用全局默认查询超时，旧单源配置已废弃）。
	timeout := config.DefaultQueryTimeout
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	logLLM(ctx, "table_enricher", "request",
		slog.String("table", t.Schema+"."+t.Name),
		slog.Int("message_count", len(messages)),
		slog.String("messages", messagesJSON(messages)),
	)

	msg, err := e.cm.Generate(ctx, messages, model.WithTemperature(float32(e.cfg.Model.Temperature)))
	if err != nil {
		logLLM(ctx, "table_enricher", "error",
			slog.String("table", t.Schema+"."+t.Name),
			slog.String("error", err.Error()),
		)
		return "", fmt.Errorf("generate description for %s.%s: %w", t.Schema, t.Name, err)
	}

	logLLM(ctx, "table_enricher", "response",
		slog.String("table", t.Schema+"."+t.Name),
		slog.String("raw", msg.Content),
	)

	desc := strings.TrimSpace(msg.Content)
	// 去除可能的 markdown 代码块围栏
	desc = strings.TrimPrefix(desc, "```")
	if idx := strings.Index(desc, "\n"); idx >= 0 {
		rest := strings.TrimSpace(desc[idx+1:])
		if rest != "" {
			desc = rest
		}
	}
	desc = strings.TrimSuffix(desc, "```")
	desc = strings.TrimSpace(desc)

	if desc == "" {
		return "", fmt.Errorf("generate description for %s.%s: empty response", t.Schema, t.Name)
	}
	return desc, nil
}
