package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// writeTempConfig 在临时目录写入一份 YAML 配置，返回其路径。
func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return path
}

// TestDurationUnmarshal 验证合法的时长字符串可被解析为 Duration
func TestDurationUnmarshal(t *testing.T) {
	cases := []struct {
		raw  string
		want time.Duration
	}{
		{"30s", 30 * time.Second},
		{"500ms", 500 * time.Millisecond},
		{"1m30s", 90 * time.Second},
		{"2h", 2 * time.Hour},
	}
	for _, c := range cases {
		var d Duration
		if err := yaml.Unmarshal([]byte(c.raw), &d); err != nil {
			t.Errorf("UnmarshalYAML(%q) unexpected error: %v", c.raw, err)
			continue
		}
		if time.Duration(d) != c.want {
			t.Errorf("UnmarshalYAML(%q) = %v, want %v", c.raw, time.Duration(d), c.want)
		}
	}
}

// TestDurationUnmarshalInvalid 验证缺少单位或非法格式的时长字符串被拒绝
func TestDurationUnmarshalInvalid(t *testing.T) {
	for _, raw := range []string{"10", "abc", "30s extra"} {
		var d Duration
		if err := yaml.Unmarshal([]byte(raw), &d); err == nil {
			t.Errorf("UnmarshalYAML(%q) should fail, got nil error", raw)
		}
	}
}

// TestDurationMarshal 验证 Duration 序列化为可读的字符串形式
func TestDurationMarshal(t *testing.T) {
	d := Duration(30 * time.Second)
	b, err := yaml.Marshal(d)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	if got := strings.TrimSpace(string(b)); got != "30s" {
		t.Errorf("MarshalYAML() = %q, want %q", got, "30s")
	}
}

// TestLoadAppliesDefaults 验证未显式配置的字段被填充默认值
func TestLoadAppliesDefaults(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: fake-key
  base_url: https://api.example.com
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Model.Provider != DefaultProvider {
		t.Errorf("provider = %q, want %q", cfg.Model.Provider, DefaultProvider)
	}
	if cfg.Model.Name != DefaultModelName {
		t.Errorf("model name = %q, want %q", cfg.Model.Name, DefaultModelName)
	}
	if cfg.Model.Temperature != DefaultTemperature {
		t.Errorf("temperature = %v, want %v", cfg.Model.Temperature, DefaultTemperature)
	}
	if cfg.Datasource.MaxRows != DefaultMaxRows {
		t.Errorf("max_rows = %d, want %d", cfg.Datasource.MaxRows, DefaultMaxRows)
	}
	if time.Duration(cfg.Datasource.QueryTimeout) != DefaultQueryTimeout {
		t.Errorf("query_timeout = %v, want %v", time.Duration(cfg.Datasource.QueryTimeout), DefaultQueryTimeout)
	}
	if cfg.Datasource.MaxConcurrency != DefaultMaxConcurrency {
		t.Errorf("max_concurrency = %d, want %d", cfg.Datasource.MaxConcurrency, DefaultMaxConcurrency)
	}
	if cfg.Retry.MaxAttempts != DefaultMaxAttempts {
		t.Errorf("max_attempts = %d, want %d", cfg.Retry.MaxAttempts, DefaultMaxAttempts)
	}
	if time.Duration(cfg.Retry.InitialBackoff) != DefaultInitialBackoff {
		t.Errorf("initial_backoff = %v, want %v", time.Duration(cfg.Retry.InitialBackoff), DefaultInitialBackoff)
	}
	if time.Duration(cfg.Sandbox.Timeout) != DefaultSandboxTimeout {
		t.Errorf("sandbox timeout = %v, want %v", time.Duration(cfg.Sandbox.Timeout), DefaultSandboxTimeout)
	}
	if cfg.Sandbox.MaxOutputBytes != DefaultMaxOutputBytes {
		t.Errorf("max_output_bytes = %d, want %d", cfg.Sandbox.MaxOutputBytes, DefaultMaxOutputBytes)
	}
	if cfg.Sandbox.PidsLimit != DefaultSandboxPidsLimit {
		t.Errorf("pids_limit = %d, want %d", cfg.Sandbox.PidsLimit, DefaultSandboxPidsLimit)
	}
	if cfg.Sandbox.KeepScripts != DefaultSandboxKeepScripts {
		t.Errorf("keep_scripts = %d, want %d", cfg.Sandbox.KeepScripts, DefaultSandboxKeepScripts)
	}
	if cfg.Sandbox.ScriptDir != DefaultScriptDir {
		t.Errorf("script_dir = %q, want %q", cfg.Sandbox.ScriptDir, DefaultScriptDir)
	}
	if cfg.Log.Dir != DefaultLogDir {
		t.Errorf("log dir = %q, want %q", cfg.Log.Dir, DefaultLogDir)
	}
	if cfg.Log.Level != DefaultLogLevel {
		t.Errorf("log level = %q, want %q", cfg.Log.Level, DefaultLogLevel)
	}
	if cfg.Debug.Devops.Enable {
		t.Error("devops enable should default to false")
	}
	if cfg.Debug.Devops.IP != DefaultDevopsIP {
		t.Errorf("devops ip = %q, want %q", cfg.Debug.Devops.IP, DefaultDevopsIP)
	}
	if cfg.Debug.Devops.Port != DefaultDevopsPort {
		t.Errorf("devops port = %q, want %q", cfg.Debug.Devops.Port, DefaultDevopsPort)
	}
	// MetaCache 默认：dir="./meta"
	if cfg.Datasource.MetaCache.Dir != "./meta" {
		t.Errorf("meta_cache dir = %q, want %q", cfg.Datasource.MetaCache.Dir, "./meta")
	}
	// MaxSampleValues 默认 20
	if cfg.Datasource.MetaCache.MaxSampleValues != 20 {
		t.Errorf("meta_cache max_sample_values = %d, want 20", cfg.Datasource.MetaCache.MaxSampleValues)
	}
	// SampleCategories 默认 nil（未设置，使用时按 true 处理）
	if cfg.Datasource.MetaCache.SampleCategories != nil {
		t.Errorf("meta_cache sample_categories = %v, want nil", *cfg.Datasource.MetaCache.SampleCategories)
	}
}

// TestLoadSandboxConfig 验证 sandbox 配置节可被显式覆盖
func TestLoadSandboxConfig(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: fake-key
  base_url: https://api.example.com
sandbox:
  enabled: true
  docker_image: nl2chart-python:3.12
  network: internal
  pids_limit: 128
  keep_scripts: 10
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Sandbox.Enabled {
		t.Error("sandbox enabled should be true")
	}
	if cfg.Sandbox.DockerImage != "nl2chart-python:3.12" {
		t.Errorf("sandbox docker_image = %q, want %q", cfg.Sandbox.DockerImage, "nl2chart-python:3.12")
	}
	if cfg.Sandbox.Network != "internal" {
		t.Errorf("sandbox network = %q, want %q", cfg.Sandbox.Network, "internal")
	}
	if cfg.Sandbox.PidsLimit != 128 {
		t.Errorf("sandbox pids_limit = %d, want 128", cfg.Sandbox.PidsLimit)
	}
	if cfg.Sandbox.KeepScripts != 10 {
		t.Errorf("sandbox keep_scripts = %d, want 10", cfg.Sandbox.KeepScripts)
	}
}

// TestLoadDevopsConfig 验证 debug.devops 配置节可被显式覆盖
func TestLoadDevopsConfig(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: fake-key
  base_url: https://api.example.com
debug:
  devops:
    enable: true
    ip: 0.0.0.0
    port: "52539"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Debug.Devops.Enable {
		t.Error("devops enable should be true")
	}
	if cfg.Debug.Devops.IP != "0.0.0.0" {
		t.Errorf("devops ip = %q, want %q", cfg.Debug.Devops.IP, "0.0.0.0")
	}
	if cfg.Debug.Devops.Port != "52539" {
		t.Errorf("devops port = %q, want %q", cfg.Debug.Devops.Port, "52539")
	}
}

// TestLoadLogConfig 验证 log 配置节可被显式覆盖
func TestLoadLogConfig(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: fake-key
  base_url: https://api.example.com
log:
  dir: /tmp/nl2chart-logs
  level: debug
  console: true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Log.Dir != "/tmp/nl2chart-logs" {
		t.Errorf("log dir = %q", cfg.Log.Dir)
	}
	if cfg.Log.Level != "debug" {
		t.Errorf("log level = %q", cfg.Log.Level)
	}
	if !cfg.Log.Console {
		t.Error("log console should be true")
	}
}

// TestLoadMetaCacheConfig 验证 datasource.meta_cache 配置节可被显式覆盖
func TestLoadMetaCacheConfig(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: fake-key
  base_url: https://api.example.com
datasource:
  meta_cache:
    dir: /tmp/nl2chart-meta
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Datasource.MetaCache.Dir != "/tmp/nl2chart-meta" {
		t.Errorf("meta_cache dir = %q, want %q", cfg.Datasource.MetaCache.Dir, "/tmp/nl2chart-meta")
	}
}

// TestLoadMetaCacheSamplingConfig 验证 sample_categories 与 max_sample_values 可被显式配置
func TestLoadMetaCacheSamplingConfig(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: fake-key
  base_url: https://api.example.com
datasource:
  meta_cache:
    sample_categories: false
    max_sample_values: 10
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Datasource.MetaCache.SampleCategories == nil {
		t.Fatal("meta_cache sample_categories = nil, want false")
	}
	if *cfg.Datasource.MetaCache.SampleCategories != false {
		t.Errorf("meta_cache sample_categories = %v, want false", *cfg.Datasource.MetaCache.SampleCategories)
	}
	if cfg.Datasource.MetaCache.MaxSampleValues != 10 {
		t.Errorf("meta_cache max_sample_values = %d, want 10", cfg.Datasource.MetaCache.MaxSampleValues)
	}
}

// TestLoadMetaCacheSampleCategoriesTrue 验证 sample_categories: true 被解析为指向 true 的 *bool
func TestLoadMetaCacheSampleCategoriesTrue(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: fake-key
  base_url: https://api.example.com
datasource:
  meta_cache:
    sample_categories: true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Datasource.MetaCache.SampleCategories == nil {
		t.Fatal("meta_cache sample_categories = nil, want true")
	}
	if *cfg.Datasource.MetaCache.SampleCategories != true {
		t.Errorf("meta_cache sample_categories = %v, want true", *cfg.Datasource.MetaCache.SampleCategories)
	}
}

// TestLoadExpandsEnv 验证 ${VAR} 占位符被环境变量值替换
func TestLoadExpandsEnv(t *testing.T) {
	t.Setenv("NL2CHART_TEST_API_KEY", "env-secret-123")
	path := writeTempConfig(t, `
model:
  api_key: ${NL2CHART_TEST_API_KEY}
  base_url: https://api.example.com
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Model.APIKey != "env-secret-123" {
		t.Errorf("api_key = %q, want %q", cfg.Model.APIKey, "env-secret-123")
	}
}

// TestLoadExpandsMissingEnv 验证未设置的环境变量展开为空后会被配置校验拦截
func TestLoadExpandsMissingEnv(t *testing.T) {
	path := writeTempConfig(t, `
model:
  api_key: ${NL2CHART_NOT_SET_VAR}
  base_url: https://api.example.com
`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load should fail when api_key expands empty, got nil error")
	}
	if !strings.Contains(err.Error(), "api_key") {
		t.Errorf("error %q should mention api_key", err.Error())
	}
}

// TestLoadValidateErrors 验证配置校验失败时返回明确错误
func TestLoadValidateErrors(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantSub string
	}{
		{
			name:    "missing api key",
			content: "model:\n  base_url: https://api.example.com\n",
			wantSub: "api_key",
		},
		{
			name:    "missing base url",
			content: "model:\n  api_key: fake\n",
			wantSub: "base_url",
		},
		{
			name:    "negative max attempts",
			content: "model:\n  api_key: fake\n  base_url: https://api.example.com\nretry:\n  max_attempts: -1\n",
			wantSub: "max_attempts",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTempConfig(t, c.content)
			_, err := Load(path)
			if err == nil {
				t.Fatal("Load should fail, got nil error")
			}
			if !strings.Contains(err.Error(), c.wantSub) {
				t.Errorf("error %q should mention %q", err.Error(), c.wantSub)
			}
		})
	}
}

// TestLoadFileErrors 验证文件不存在与非法 YAML 时返回错误
func TestLoadFileErrors(t *testing.T) {
	// 文件不存在
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("Load of missing file should fail, got nil error")
	}

	// 非法 YAML
	path := writeTempConfig(t, "model: [unclosed")
	if _, err := Load(path); err == nil {
		t.Error("Load of invalid YAML should fail, got nil error")
	}
}

// TestValidate 直接验证 Validate 的各分支
func TestValidate(t *testing.T) {
	if err := (&Config{}).Validate(); err == nil {
		t.Error("Validate of empty config should fail, got nil error")
	}

	cfg := &Config{Model: ModelConfig{APIKey: "k", BaseURL: "http://x"}}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate of minimal valid config: %v", err)
	}

	cfg.Retry.MaxAttempts = -1
	if err := cfg.Validate(); err == nil {
		t.Error("Validate with negative max_attempts should fail, got nil error")
	}
}
