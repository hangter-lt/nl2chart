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

// minimalModel 返回满足校验的 model 配置 YAML 片段。
const minimalModel = "model:\n  api_key: fake-key\n  base_url: https://api.example.com\n"

// minimalDatasource 返回一个满足校验的单个数据源 YAML 片段。
const minimalDatasource = "datasources:\n  - name: demo\n    type: mysql\n    dsn: \"user:pass@tcp(127.0.0.1:3306)/demo\"\n    query_timeout: 30s\n"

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
	path := writeTempConfig(t, minimalModel+minimalDatasource)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Environment != EnvProduction {
		t.Errorf("environment = %q, want %q", cfg.Environment, EnvProduction)
	}
	if !cfg.IsProduction() {
		t.Error("IsProduction() should be true for default environment")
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
	ds := cfg.Datasources[0]
	if ds.MaxRows != DefaultMaxRows {
		t.Errorf("max_rows = %d, want %d", ds.MaxRows, DefaultMaxRows)
	}
	if time.Duration(ds.QueryTimeout) != DefaultQueryTimeout {
		t.Errorf("query_timeout = %v, want %v", time.Duration(ds.QueryTimeout), DefaultQueryTimeout)
	}
	if time.Duration(ds.ConnectTimeout) != DefaultConnectTimeout {
		t.Errorf("connect_timeout = %v, want %v", time.Duration(ds.ConnectTimeout), DefaultConnectTimeout)
	}
	if time.Duration(ds.ReadTimeout) != DefaultQueryTimeout+DefaultReadTimeoutBuffer {
		t.Errorf("read_timeout = %v, want %v", time.Duration(ds.ReadTimeout), DefaultQueryTimeout+DefaultReadTimeoutBuffer)
	}
	if ds.MaxConcurrency != DefaultMaxConcurrency {
		t.Errorf("max_concurrency = %d, want %d", ds.MaxConcurrency, DefaultMaxConcurrency)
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
	// MetaCache 全局默认：dir=DefaultMetaCacheDir
	if cfg.MetaCache.Dir != DefaultMetaCacheDir {
		t.Errorf("meta_cache dir = %q, want %q", cfg.MetaCache.Dir, DefaultMetaCacheDir)
	}
	// MaxSampleValues 默认 20
	if cfg.MetaCache.MaxSampleValues != DefaultMaxSampleValues {
		t.Errorf("meta_cache max_sample_values = %d, want %d", cfg.MetaCache.MaxSampleValues, DefaultMaxSampleValues)
	}
	// SampleCategories 默认 nil（未设置，使用时按 true 处理）
	if cfg.MetaCache.SampleCategories != nil {
		t.Errorf("meta_cache sample_categories = %v, want nil", *cfg.MetaCache.SampleCategories)
	}
}

// TestLoadMultiDatasource 验证多数据源（mysql/postgres/clickhouse 各一）同时加载成功
func TestLoadMultiDatasource(t *testing.T) {
	path := writeTempConfig(t, "environment: test\n"+minimalModel+`
datasources:
  - name: sales_pg
    type: postgres
    dsn: "postgres://user:pass@pg-host:5432/sales?sslmode=disable"
    schemas: ["public"]
    whitelist_mode: true
    include_tables: ["public.orders", "public.customers"]
  - name: metrics_ck
    type: clickhouse
    dsn: "clickhouse://user:pass@ck-host:9000/default"
  - name: orders_mysql
    type: mysql
    dsn: "user:pass@tcp(mysql-host:3306)/orders?charset=utf8&parseTime=True&loc=Local"
    max_rows: 500
    query_timeout: 15s
    max_concurrency: 2
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Datasources) != 3 {
		t.Fatalf("datasources len = %d, want 3", len(cfg.Datasources))
	}

	pg := cfg.Datasources[0]
	if pg.Name != "sales_pg" || pg.Type != TypePostgres {
		t.Errorf("source[0] = (%q, %q), want (sales_pg, postgres)", pg.Name, pg.Type)
	}
	if !pg.WhitelistMode || len(pg.IncludeTables) != 2 {
		t.Errorf("source[0] whitelist = %v %v, want true [public.orders public.customers]", pg.WhitelistMode, pg.IncludeTables)
	}
	// 未显式配置的查询参数回退内置默认
	if pg.MaxRows != DefaultMaxRows {
		t.Errorf("source[0] max_rows = %d, want %d", pg.MaxRows, DefaultMaxRows)
	}
	if time.Duration(pg.QueryTimeout) != DefaultQueryTimeout {
		t.Errorf("source[0] query_timeout = %v, want %v", time.Duration(pg.QueryTimeout), DefaultQueryTimeout)
	}
	if pg.MaxConcurrency != DefaultMaxConcurrency {
		t.Errorf("source[0] max_concurrency = %d, want %d", pg.MaxConcurrency, DefaultMaxConcurrency)
	}

	ck := cfg.Datasources[1]
	if ck.Name != "metrics_ck" || ck.Type != TypeClickHouse {
		t.Errorf("source[1] = (%q, %q), want (metrics_ck, clickhouse)", ck.Name, ck.Type)
	}

	my := cfg.Datasources[2]
	if my.Name != "orders_mysql" || my.Type != TypeMySQL {
		t.Errorf("source[2] = (%q, %q), want (orders_mysql, mysql)", my.Name, my.Type)
	}
	// 显式配置优先于默认
	if my.MaxRows != 500 {
		t.Errorf("source[2] max_rows = %d, want 500", my.MaxRows)
	}
	if time.Duration(my.QueryTimeout) != 15*time.Second {
		t.Errorf("source[2] query_timeout = %v, want 15s", time.Duration(my.QueryTimeout))
	}
	if my.MaxConcurrency != 2 {
		t.Errorf("source[2] max_concurrency = %d, want 2", my.MaxConcurrency)
	}
}

// TestLoadSandboxConfig 验证 sandbox 配置节可被显式覆盖
func TestLoadSandboxConfig(t *testing.T) {
	path := writeTempConfig(t, minimalModel+minimalDatasource+`
sandbox:
  enabled: true
  docker_image: nl2chart-python:3.12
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
	if cfg.Sandbox.PidsLimit != 128 {
		t.Errorf("sandbox pids_limit = %d, want 128", cfg.Sandbox.PidsLimit)
	}
	if cfg.Sandbox.KeepScripts != 10 {
		t.Errorf("sandbox keep_scripts = %d, want 10", cfg.Sandbox.KeepScripts)
	}
}

// TestLoadDevopsConfig 验证 debug.devops 配置节可被显式覆盖
func TestLoadDevopsConfig(t *testing.T) {
	path := writeTempConfig(t, minimalModel+minimalDatasource+`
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
	path := writeTempConfig(t, minimalModel+minimalDatasource+`
log:
  dir: /tmp/nl2chart-logs
  level: debug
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
}

// TestLoadAppliesServerDefaults 验证 server 配置节未显式配置时填充默认值
func TestLoadAppliesServerDefaults(t *testing.T) {
	path := writeTempConfig(t, minimalModel+minimalDatasource)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Host != DefaultServerHost {
		t.Errorf("server host = %q, want %q", cfg.Server.Host, DefaultServerHost)
	}
	if cfg.Server.Port != DefaultServerPort {
		t.Errorf("server port = %q, want %q", cfg.Server.Port, DefaultServerPort)
	}
	if cfg.Server.StaticDir != DefaultServerStaticDir {
		t.Errorf("server static_dir = %q, want %q", cfg.Server.StaticDir, DefaultServerStaticDir)
	}
	if cfg.Server.DataDir != DefaultServerDataDir {
		t.Errorf("server data_dir = %q, want %q", cfg.Server.DataDir, DefaultServerDataDir)
	}
}

// TestLoadServerConfig 验证 server 配置节可被显式覆盖
func TestLoadServerConfig(t *testing.T) {
	path := writeTempConfig(t, minimalModel+minimalDatasource+`
server:
  host: 127.0.0.1
  port: "9090"
  static_dir: /tmp/nl2chart-web
  data_dir: /tmp/nl2chart-data
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Host != "127.0.0.1" {
		t.Errorf("server host = %q, want 127.0.0.1", cfg.Server.Host)
	}
	if cfg.Server.Port != "9090" {
		t.Errorf("server port = %q, want 9090", cfg.Server.Port)
	}
	if cfg.Server.StaticDir != "/tmp/nl2chart-web" {
		t.Errorf("server static_dir = %q", cfg.Server.StaticDir)
	}
	if cfg.Server.DataDir != "/tmp/nl2chart-data" {
		t.Errorf("server data_dir = %q", cfg.Server.DataDir)
	}
}

// TestLoadServerPortInvalid 验证非法端口（越界/非数字）被配置校验拒绝
func TestLoadServerPortInvalid(t *testing.T) {
	cases := []struct {
		name string
		port string
	}{
		{name: "zero", port: "0"},
		{name: "too large", port: "65536"},
		{name: "negative", port: "-1"},
		{name: "not a number", port: "abc"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTempConfig(t, minimalModel+minimalDatasource+"server:\n  port: \""+c.port+"\"\n")
			_, err := Load(path)
			if err == nil {
				t.Fatalf("Load with port %q should fail, got nil error", c.port)
			}
			if !strings.Contains(err.Error(), "server.port") {
				t.Errorf("error %q should mention server.port", err.Error())
			}
		})
	}
}

// TestLoadMetaCacheConfig 验证顶层 meta_cache 配置节可被显式覆盖
func TestLoadMetaCacheConfig(t *testing.T) {
	path := writeTempConfig(t, minimalModel+minimalDatasource+`
meta_cache:
  dir: /tmp/nl2chart-meta
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MetaCache.Dir != "/tmp/nl2chart-meta" {
		t.Errorf("meta_cache dir = %q, want %q", cfg.MetaCache.Dir, "/tmp/nl2chart-meta")
	}
}

// TestLoadMetaCacheSamplingConfig 验证 sample_categories 与 max_sample_values 可被显式配置
func TestLoadMetaCacheSamplingConfig(t *testing.T) {
	path := writeTempConfig(t, minimalModel+minimalDatasource+`
meta_cache:
  sample_categories: false
  max_sample_values: 10
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MetaCache.SampleCategories == nil {
		t.Fatal("meta_cache sample_categories = nil, want false")
	}
	if *cfg.MetaCache.SampleCategories != false {
		t.Errorf("meta_cache sample_categories = %v, want false", *cfg.MetaCache.SampleCategories)
	}
	if cfg.MetaCache.MaxSampleValues != 10 {
		t.Errorf("meta_cache max_sample_values = %d, want 10", cfg.MetaCache.MaxSampleValues)
	}
}

// TestLoadMetaCacheSampleCategoriesTrue 验证 sample_categories: true 被解析为指向 true 的 *bool
func TestLoadMetaCacheSampleCategoriesTrue(t *testing.T) {
	path := writeTempConfig(t, minimalModel+minimalDatasource+`
meta_cache:
  sample_categories: true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MetaCache.SampleCategories == nil {
		t.Fatal("meta_cache sample_categories = nil, want true")
	}
	if *cfg.MetaCache.SampleCategories != true {
		t.Errorf("meta_cache sample_categories = %v, want true", *cfg.MetaCache.SampleCategories)
	}
}

// TestLoadExpandsEnv 验证 ${VAR} 占位符被环境变量值替换
func TestLoadExpandsEnv(t *testing.T) {
	t.Setenv("NL2CHART_TEST_API_KEY", "env-secret-123")
	path := writeTempConfig(t, `
model:
  api_key: ${NL2CHART_TEST_API_KEY}
  base_url: https://api.example.com
`+minimalDatasource)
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
`+minimalDatasource)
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
			content: "model:\n  base_url: https://api.example.com\n" + minimalDatasource,
			wantSub: "api_key",
		},
		{
			name:    "missing base url",
			content: "model:\n  api_key: fake\n" + minimalDatasource,
			wantSub: "base_url",
		},
		{
			name:    "negative max attempts",
			content: minimalModel + minimalDatasource + "retry:\n  max_attempts: -1\n",
			wantSub: "max_attempts",
		},
		{
			name:    "empty datasources",
			content: minimalModel + "datasources: []\n",
			wantSub: "datasources is empty",
		},
		{
			name:    "legacy datasource block residue",
			content: minimalModel + "datasource:\n  type: mysql\n  dsn: \"user:pass@tcp(127.0.0.1:3306)/demo\"\n",
			wantSub: "已废弃",
		},
		{
			name:    "whitelist mode without tables",
			content: minimalModel + "datasources:\n  - name: demo\n    type: mysql\n    dsn: \"d\"\n    whitelist_mode: true\n",
			wantSub: "include_tables",
		},
		{
			name:    "invalid whitelist entry",
			content: minimalModel + "datasources:\n  - name: demo\n    type: mysql\n    dsn: \"d\"\n    whitelist_mode: true\n    include_tables: [\"db.table.*\"]\n",
			wantSub: "include_tables entry",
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

	cfg := &Config{
		Model:       ModelConfig{APIKey: "k", BaseURL: "http://x"},
		Datasources: []SourceConfig{{Name: "demo", Type: TypeMySQL, DSN: "d", QueryTimeout: Duration(DefaultQueryTimeout)}},
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate of minimal valid config: %v", err)
	}

	cfg.Retry.MaxAttempts = -1
	if err := cfg.Validate(); err == nil {
		t.Error("Validate with negative max_attempts should fail, got nil error")
	}
}

// TestValidateDatasourceErrors 直接验证数据源校验的失败分支
func TestValidateDatasourceErrors(t *testing.T) {
	cases := []struct {
		name    string
		sources []SourceConfig
		wantSub string
	}{
		{
			name:    "empty list",
			sources: nil,
			wantSub: "datasources is empty",
		},
		{
			name:    "missing name",
			sources: []SourceConfig{{Type: TypeMySQL, DSN: "d"}},
			wantSub: "name is required",
		},
		{
			name:    "name with dot",
			sources: []SourceConfig{{Name: "a.b", Type: TypeMySQL, DSN: "d"}},
			wantSub: "must not contain",
		},
		{
			name:    "duplicated name",
			sources: []SourceConfig{{Name: "x", Type: TypeMySQL, DSN: "d"}, {Name: "x", Type: TypePostgres, DSN: "d"}},
			wantSub: "duplicated",
		},
		{
			name:    "unknown type",
			sources: []SourceConfig{{Name: "x", Type: "mongodb", DSN: "d"}},
			wantSub: "unsupported type",
		},
		{
			name:    "empty dsn",
			sources: []SourceConfig{{Name: "x", Type: TypeMySQL}},
			wantSub: "dsn is required",
		},
		{
			name:    "whitelist empty tables",
			sources: []SourceConfig{{Name: "x", Type: TypeMySQL, DSN: "d", WhitelistMode: true}},
			wantSub: "include_tables is empty",
		},
		{
			name:    "invalid entry three parts",
			sources: []SourceConfig{{Name: "x", Type: TypeMySQL, DSN: "d", WhitelistMode: true, IncludeTables: []string{"a.b.c"}}},
			wantSub: "include_tables entry",
		},
		{
			name:    "invalid entry leading dot",
			sources: []SourceConfig{{Name: "x", Type: TypeMySQL, DSN: "d", WhitelistMode: true, IncludeTables: []string{".t"}}},
			wantSub: "include_tables entry",
		},
		{
			name:    "invalid entry empty string",
			sources: []SourceConfig{{Name: "x", Type: TypeMySQL, DSN: "d", WhitelistMode: true, IncludeTables: []string{""}}},
			wantSub: "include_tables entry is empty",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := &Config{Environment: EnvTest, Model: ModelConfig{APIKey: "k", BaseURL: "http://x"}, Datasources: c.sources}
			err := cfg.Validate()
			if err == nil {
				t.Fatal("Validate should fail, got nil error")
			}
			if !strings.Contains(err.Error(), c.wantSub) {
				t.Errorf("error %q should mention %q", err.Error(), c.wantSub)
			}
		})
	}
}

// TestValidateWhitelistEntry 直接验证白名单条目格式校验的合法分支
func TestValidateWhitelistEntry(t *testing.T) {
	valid := []string{"public.orders", "public.*", "*", "users"}
	for _, e := range valid {
		if err := validateWhitelistEntry(e); err != nil {
			t.Errorf("validateWhitelistEntry(%q) unexpected error: %v", e, err)
		}
	}
}

// TestValidateLegacyBlock 验证旧 datasource 块残留（即使 datasources 合法）也会报错
func TestValidateLegacyBlock(t *testing.T) {
	cfg := &Config{
		Model:       ModelConfig{APIKey: "k", BaseURL: "http://x"},
		Datasources: []SourceConfig{{Name: "demo", Type: TypeMySQL, DSN: "d"}},
		Datasource:  &DatasourceConfig{Type: "mysql", DSN: "legacy"},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate with legacy datasource block should fail, got nil error")
	}
	if !strings.Contains(err.Error(), "datasource") {
		t.Errorf("error %q should mention datasource", err.Error())
	}
}

// TestLoadEnvironmentExplicit 验证 environment: test 被正确解析为非生产环境。
func TestLoadEnvironmentExplicit(t *testing.T) {
	path := writeTempConfig(t, "environment: test\n"+minimalModel+minimalDatasource)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Environment != EnvTest {
		t.Errorf("environment = %q, want %q", cfg.Environment, EnvTest)
	}
	if cfg.IsProduction() {
		t.Error("IsProduction() should be false for test environment")
	}
}

// TestLoadEnvironmentProduction 验证 environment: production 被解析为生产环境。
func TestLoadEnvironmentProduction(t *testing.T) {
	path := writeTempConfig(t, "environment: production\n"+minimalModel+minimalDatasource)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Environment != EnvProduction {
		t.Errorf("environment = %q, want %q", cfg.Environment, EnvProduction)
	}
	if !cfg.IsProduction() {
		t.Error("IsProduction() should be true for production environment")
	}
}

// TestValidateEnvironmentInvalid 验证非法 environment 取值被校验拒绝。
func TestValidateEnvironmentInvalid(t *testing.T) {
	path := writeTempConfig(t, "environment: staging\n"+minimalModel+minimalDatasource)
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load with invalid environment should fail, got nil error")
	}
	if !strings.Contains(err.Error(), "environment") {
		t.Errorf("error %q should mention environment", err.Error())
	}
}

// TestLoadTimeoutDefaults 验证未显式配置 query_timeout/connect_timeout/read_timeout 时回退默认值。
func TestLoadTimeoutDefaults(t *testing.T) {
	path := writeTempConfig(t, minimalModel+"datasources:\n  - name: demo\n    type: mysql\n    dsn: \"user:pass@tcp(127.0.0.1:3306)/demo\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ds := cfg.Datasources[0]
	if got := time.Duration(ds.QueryTimeout); got != DefaultQueryTimeout {
		t.Errorf("query_timeout = %v, want %v", got, DefaultQueryTimeout)
	}
	if got := time.Duration(ds.ConnectTimeout); got != DefaultConnectTimeout {
		t.Errorf("connect_timeout = %v, want %v", got, DefaultConnectTimeout)
	}
	if got := time.Duration(ds.ReadTimeout); got != DefaultQueryTimeout+DefaultReadTimeoutBuffer {
		t.Errorf("read_timeout = %v, want %v", got, DefaultQueryTimeout+DefaultReadTimeoutBuffer)
	}
}

// TestLoadConnectReadTimeoutExplicit 验证 connect_timeout 与 read_timeout 可被显式覆盖。
func TestLoadConnectReadTimeoutExplicit(t *testing.T) {
	path := writeTempConfig(t, minimalModel+"datasources:\n  - name: demo\n    type: mysql\n    dsn: \"user:pass@tcp(127.0.0.1:3306)/demo\"\n    query_timeout: 30s\n    connect_timeout: 10s\n    read_timeout: 45s\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ds := cfg.Datasources[0]
	if got := time.Duration(ds.ConnectTimeout); got != 10*time.Second {
		t.Errorf("connect_timeout = %v, want 10s", got)
	}
	if got := time.Duration(ds.ReadTimeout); got != 45*time.Second {
		t.Errorf("read_timeout = %v, want 45s", got)
	}
}

// TestLoadReadTimeoutMustExceedQueryTimeout 验证 read_timeout 小于等于 query_timeout 被拒绝。
func TestLoadReadTimeoutMustExceedQueryTimeout(t *testing.T) {
	path := writeTempConfig(t, minimalModel+"datasources:\n  - name: demo\n    type: mysql\n    dsn: \"user:pass@tcp(127.0.0.1:3306)/demo\"\n    query_timeout: 30s\n    read_timeout: 30s\n")
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load should fail when read_timeout is not greater than query_timeout, got nil error")
	}
	if !strings.Contains(err.Error(), "read_timeout") {
		t.Errorf("error %q should mention read_timeout", err.Error())
	}
}
