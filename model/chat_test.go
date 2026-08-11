package model

import (
	"context"
	"testing"

	"nl2chart/config"
)

// TestNewSupportedProviders 验证受支持的 provider 均可创建模型实例（无需联网）
func TestNewSupportedProviders(t *testing.T) {
	for _, provider := range []string{"", "openai-compatible", "openai", "deepseek"} {
		cm, err := New(context.Background(), &config.ModelConfig{
			Provider:    provider,
			BaseURL:     "http://127.0.0.1:0",
			APIKey:      "fake",
			Name:        "fake",
			Temperature: 0.1,
		})
		if err != nil {
			t.Errorf("New(provider=%q): %v", provider, err)
			continue
		}
		if cm == nil {
			t.Errorf("New(provider=%q) returned nil model", provider)
		}
	}
}

// TestNewUnsupportedProvider 验证不支持的 provider 返回错误
func TestNewUnsupportedProvider(t *testing.T) {
	if _, err := New(context.Background(), &config.ModelConfig{Provider: "anthropic"}); err == nil {
		t.Error("New with unsupported provider should fail, got nil error")
	}
}

// TestNewMissingAPIKey 验证缺少 API Key 时创建失败
func TestNewMissingAPIKey(t *testing.T) {
	if _, err := New(context.Background(), &config.ModelConfig{
		Provider: "openai-compatible",
		BaseURL:  "http://127.0.0.1:0",
		Name:     "fake",
	}); err == nil {
		t.Error("New with empty api_key should fail, got nil error")
	}
}
