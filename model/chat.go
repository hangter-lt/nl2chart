// Package model 负责创建与配置大语言模型（LLM）聊天客户端。
package model

import (
	"context"
	"errors"
	"fmt"

	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"

	"nl2chart/config"
)

// ChatModel 是大语言模型聊天客户端的类型别名，统一基于 eino 的 BaseChatModel。
type ChatModel = model.BaseChatModel

// New 根据配置创建对应 Provider 的聊天模型实例（JSON 模式，默认用于 clarify/nl2sql/option_gen）。
func New(ctx context.Context, cfg *config.ModelConfig) (ChatModel, error) {
	return NewWithMode(ctx, cfg, ModeJSON)
}

// Mode 表示模型输出模式（决定是否强制 JSON 格式响应）。
type Mode int

const (
	// ModeJSON 启用 response_format=json_object，用于 clarify/nl2sql/option_gen 等需要结构化输出的节点。
	ModeJSON Mode = iota
	// ModeText 纯文本模式，不设置 response_format，用于表描述生成等需要自然语言文本的场景。
	ModeText
)

// NewWithMode 根据指定输出模式创建聊天模型实例。
func NewWithMode(ctx context.Context, cfg *config.ModelConfig, mode Mode) (ChatModel, error) {
	switch cfg.Provider {
	case "", "openai-compatible", "openai", "deepseek":
		return newOpenAICompatible(ctx, cfg, mode)
	default:
		return nil, fmt.Errorf("model: unsupported provider %q", cfg.Provider)
	}
}

// newOpenAICompatible 创建 OpenAI 兼容协议的聊天模型。
// mode=ModeJSON 时启用 response_format=json_object 强制 JSON 输出；
// mode=ModeText 时不设置格式限制，用于纯文本生成场景。
func newOpenAICompatible(ctx context.Context, cfg *config.ModelConfig, mode Mode) (ChatModel, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("model: api_key is empty")
	}

	temperature := float32(cfg.Temperature)

	modelConfig := &openai.ChatModelConfig{
		APIKey:      cfg.APIKey,
		BaseURL:     cfg.BaseURL,
		Model:       cfg.Name,
		Temperature: &temperature,
	}
	// JSON 模式下强制模型以 JSON 对象格式返回，便于程序化解析。
	// 注意：DeepSeek API 要求 JSON 模式下 prompt 必须包含 "json" 关键字。
	if mode == ModeJSON {
		modelConfig.ResponseFormat = &openai.ChatCompletionResponseFormat{
			Type: openai.ChatCompletionResponseFormatTypeJSONObject,
		}
	}

	cm, err := openai.NewChatModel(ctx, modelConfig)
	if err != nil {
		return nil, fmt.Errorf("model: create chat model: %w", err)
	}
	return cm, nil
}
