// Package config 负责加载配置文件，并完成默认值填充、环境变量注入与配置校验。
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultProvider 默认的模型提供方（OpenAI 兼容协议）。
	DefaultProvider = "openai-compatible"
	// DefaultModelName 默认使用的模型名称。
	DefaultModelName = "deepseek-chat"
	// DefaultTemperature 默认采样温度。
	DefaultTemperature = 0.1
	// DefaultMaxRows 单次查询返回的最大行数。
	DefaultMaxRows = 1000
	// DefaultQueryTimeout 单次查询默认超时时间。
	DefaultQueryTimeout = 30 * time.Second
	// DefaultConnectTimeout 建立数据库连接默认超时时间。
	DefaultConnectTimeout = 5 * time.Second
	// DefaultReadTimeoutBuffer read_timeout 相对 query_timeout 的默认缓冲时长。
	DefaultReadTimeoutBuffer = 5 * time.Second
	// DefaultMaxConcurrency 查询默认最大并发度。
	DefaultMaxConcurrency = 4
	// DefaultMetaCacheDir 元数据缓存默认目录。
	DefaultMetaCacheDir = "./meta"
	// DefaultMaxSampleValues 分类列采样默认最大去重值数量。
	DefaultMaxSampleValues = 20
	// DefaultMaxAttempts 默认最大重试次数。
	DefaultMaxAttempts = 1
	// DefaultInitialBackoff 默认初始重试退避时长。
	DefaultInitialBackoff = 500 * time.Millisecond
	// DefaultSandboxTimeout 沙箱执行默认超时时间。
	DefaultSandboxTimeout = 60 * time.Second
	// DefaultMaxOutputBytes 沙箱执行默认最大输出字节数。
	DefaultMaxOutputBytes = 1048576
	// DefaultSandboxPidsLimit 沙箱容器默认 PID 数量上限。
	DefaultSandboxPidsLimit = 64
	// DefaultSandboxKeepScripts 宿主留痕脚本默认保留最近次数。
	DefaultSandboxKeepScripts = 20
	// DefaultScriptDir 默认脚本保留目录（当前目录下的 scripts 子目录）。
	DefaultScriptDir = "./scripts"
	// DefaultLogDir 默认日志输出目录。
	DefaultLogDir = "./logs"
	// DefaultLogLevel 默认日志级别。
	DefaultLogLevel = "info"
	// DefaultDevopsIP Eino Dev 调试服务默认监听地址（仅本机可连）。
	DefaultDevopsIP = "127.0.0.1"
	// DefaultDevopsPort Eino Dev 调试服务默认监听端口。
	DefaultDevopsPort = "52538"
	// DefaultServerHost Web HTTP 服务默认监听地址（0.0.0.0 表示所有网卡）。
	DefaultServerHost = "0.0.0.0"
	// DefaultServerPort Web HTTP 服务默认监听端口。
	DefaultServerPort = "8080"
	// DefaultServerStaticDir 前端静态资源默认目录（SPA 构建产物）。
	DefaultServerStaticDir = "./web/dist"
	// DefaultServerDataDir 会话数据持久化默认目录（每条会话一个 JSON 文件）。
	DefaultServerDataDir = "./data"
)

// 运行环境取值。
const (
	// EnvProduction 生产环境：数据源账号必须只读，初始化时探测并拦截写权限。
	EnvProduction = "production"
	// EnvTest 测试环境：不做只读校验，便于本地联调。
	EnvTest = "test"
)

// 支持的数据源类型。
const (
	// TypeMySQL MySQL 数据源。
	TypeMySQL = "mysql"
	// TypePostgres PostgreSQL 数据源。
	TypePostgres = "postgres"
	// TypeClickHouse ClickHouse 数据源。
	TypeClickHouse = "clickhouse"
	// TypeOracle Oracle 数据源。
	TypeOracle = "oracle"
	// TypeSQLServer SQL Server 数据源。
	TypeSQLServer = "sqlserver"
)

// SupportedSourceTypes 支持的数据源类型集合（校验用）。
var SupportedSourceTypes = map[string]bool{
	TypeMySQL:      true,
	TypePostgres:   true,
	TypeClickHouse: true,
	TypeOracle:     true,
	TypeSQLServer:  true,
}

// Config 是应用总配置，对应配置文件（如 config.yaml）的顶层结构。
type Config struct {
	// Environment 运行环境：production / test。production 下数据源必须为只读账号
	// （初始化时运行时探测并拦截写权限），test 跳过只读校验。
	Environment string `yaml:"environment"`
	// Model 大语言模型相关配置。
	Model ModelConfig `yaml:"model"`
	// Datasources 数据源配置列表（唯一数据源形态）：全部数据源同时载入并参与运算，无默认数据源。
	Datasources []SourceConfig `yaml:"datasources"`
	// Datasource 旧单源配置块（已废弃，有意的 BREAKING 变更）。
	// 仅用于在 Validate 中检测残留并提示迁移，业务层不再使用。
	Datasource *DatasourceConfig `yaml:"datasource"`
	// MetaCache 元数据缓存全局配置（作用于所有数据源）。
	MetaCache MetaCacheConfig `yaml:"meta_cache"`
	// Retry 请求重试相关配置。
	Retry RetryConfig `yaml:"retry"`
	// Sandbox Python 沙箱执行相关配置。
	Sandbox SandboxConfig `yaml:"sandbox"`
	// Log 日志输出相关配置。
	Log LogConfig `yaml:"log"`
	// Debug 调试选项。
	Debug DebugConfig `yaml:"debug"`
	// Server Web 后端 HTTP API 服务配置。
	Server ServerConfig `yaml:"server"`
}

// ServerConfig Web 后端 HTTP API 服务配置。
type ServerConfig struct {
	// Host 监听地址，默认 0.0.0.0（所有网卡）。
	Host string `yaml:"host"`
	// Port 监听端口（1-65535）。
	Port string `yaml:"port"`
	// StaticDir 前端静态资源目录（SPA 构建产物），目录不存在或为空时仅提供 API。
	StaticDir string `yaml:"static_dir"`
	// DataDir 会话数据持久化目录，每条会话对应一个 JSON 文件。
	DataDir string `yaml:"data_dir"`
}

// ModelConfig 大语言模型配置。
type ModelConfig struct {
	// Provider 模型提供方，当前支持 openai-compatible 等。
	Provider string `yaml:"provider"`
	// BaseURL API 基础地址。
	BaseURL string `yaml:"base_url"`
	// APIKey API 密钥，支持以 ${ENV} 形式引用环境变量。
	APIKey string `yaml:"api_key"`
	// Name 模型名称。
	Name string `yaml:"name"`
	// Temperature 采样温度。
	Temperature float64 `yaml:"temperature"`
}

// SourceConfig 单个数据源配置。
type SourceConfig struct {
	// Name 数据源名称，用于限定表名（<源名>.<库名>.<表名>）与查询路由，禁止包含 "."。
	Name string `yaml:"name"`
	// Type 数据源类型：mysql / postgres / clickhouse / oracle / sqlserver。
	Type string `yaml:"type"`
	// DSN 用于执行查询的数据库连接串。
	DSN string `yaml:"dsn"`
	// MetaDSN 用于读取元数据的连接串，为空时复用 DSN。
	MetaDSN string `yaml:"meta_dsn"`
	// SandboxDSN 沙箱容器内连接数据库的连接串，为空时复用 DSN。
	SandboxDSN string `yaml:"sandbox_dsn"`
	// Schemas 限定元数据扫描的 schema（库）列表，为空时按各类型默认规则枚举。
	Schemas []string `yaml:"schemas"`
	// WhitelistMode 是否开启白名单模式。开启后仅白名单内的表可被系统查询。
	WhitelistMode bool `yaml:"whitelist_mode"`
	// IncludeTables 白名单表条目，格式：schema.table / schema.* / * / 裸 table。
	IncludeTables []string `yaml:"include_tables"`
	// MaxRows 单次查询返回的最大行数，缺省回退 DefaultMaxRows。
	MaxRows int `yaml:"max_rows"`
	// QueryTimeout 单次查询超时时间，缺省回退 DefaultQueryTimeout。
	QueryTimeout Duration `yaml:"query_timeout"`
	// ConnectTimeout 建立数据库连接的最大等待时间，缺省回退 DefaultConnectTimeout。
	ConnectTimeout Duration `yaml:"connect_timeout"`
	// ReadTimeout 网络读写兜底超时，缺省取 query_timeout 加缓冲，须大于 query_timeout。
	ReadTimeout Duration `yaml:"read_timeout"`
	// MaxConcurrency 查询最大并发度，缺省回退 DefaultMaxConcurrency。
	MaxConcurrency int `yaml:"max_concurrency"`
}

// DatasourceConfig 旧单源数据源配置（已废弃）。
// 仅保留用于检测旧 `datasource` 配置块残留并提示迁移；业务层不再使用。
type DatasourceConfig struct {
	Type           string   `yaml:"type"`
	DSN            string   `yaml:"dsn"`
	MetaDSN        string   `yaml:"meta_dsn"`
	SandboxDSN     string   `yaml:"sandbox_dsn"`
	MaxRows        int      `yaml:"max_rows"`
	QueryTimeout   Duration `yaml:"query_timeout"`
	MaxConcurrency int      `yaml:"max_concurrency"`
}

// MetaCacheConfig 元数据按需加载缓存配置。
type MetaCacheConfig struct {
	// Dir 缓存文件目录。
	Dir string `yaml:"dir"`
	// SampleCategories 是否启用低基数列采样。使用指针类型区分"未设置"（nil，默认 true）
	// 与"显式关闭"（false）。
	SampleCategories *bool `yaml:"sample_categories"`
	// MaxSampleValues 采样最大去重值数量（默认 20）。
	MaxSampleValues int `yaml:"max_sample_values"`
}

// RetryConfig 请求重试策略配置。
type RetryConfig struct {
	// MaxAttempts 最大重试次数。
	MaxAttempts int `yaml:"max_attempts"`
	// InitialBackoff 首次重试的退避时长，后续重试按策略递增。
	InitialBackoff Duration `yaml:"initial_backoff"`
}

// SandboxConfig Python 沙箱执行配置。
type SandboxConfig struct {
	// Enabled 是否启用 Python 沙箱执行功能。
	Enabled bool `yaml:"enabled"`
	// DockerImage 沙箱使用的 Docker 镜像。
	DockerImage string `yaml:"docker_image"`
	// MemoryLimit 沙箱内存上限（如 "512m"）。
	MemoryLimit string `yaml:"memory_limit"`
	// CPULimit 沙箱 CPU 配额（核数）。
	CPULimit int `yaml:"cpu_limit"`
	// Timeout 沙箱执行超时时间。
	Timeout Duration `yaml:"timeout"`
	// MaxOutputBytes 沙箱最大输出字节数。
	MaxOutputBytes int `yaml:"max_output_bytes"`
	// PidsLimit 沙箱容器 PID 数量上限。
	PidsLimit int `yaml:"pids_limit"`
	// KeepScripts 宿主留痕脚本保留最近次数（超限自动清理）。
	KeepScripts int `yaml:"keep_scripts"`
	// ScriptDir 宿主留痕脚本保留目录，留空则使用默认 ./scripts。
	ScriptDir string `yaml:"script_dir"`
}

// DebugConfig 调试选项配置。
type DebugConfig struct {
	// EnableCallback 是否启用模型流式回调。
	EnableCallback bool `yaml:"enable_callback"`
	// LogSQL 是否打印执行的 SQL。
	LogSQL bool `yaml:"log_sql"`
	// Devops Eino Dev 可视化调试服务配置。
	Devops DevopsConfig `yaml:"devops"`
}

// DevopsConfig Eino Dev 可视化调试服务配置。
type DevopsConfig struct {
	// Enable 是否启用 Eino Dev 调试服务（需在流水线编译前启动）。
	Enable bool `yaml:"enable"`
	// IP 调试服务监听地址，默认仅允许本机连接（127.0.0.1）。
	IP string `yaml:"ip"`
	// Port 调试服务监听端口，默认 52538。
	Port string `yaml:"port"`
}

// LogConfig 日志输出配置。
type LogConfig struct {
	// Dir 日志输出目录，按类别（llm/sql/session/all）分文件写入。
	Dir string `yaml:"dir"`
	// Level 日志级别：debug/info/warn/error。
	Level string `yaml:"level"`
}

// Duration 基于 time.Duration 的类型，支持在 YAML 中以字符串形式书写（如 "30s"）。
type Duration time.Duration

// UnmarshalYAML 将 YAML 中的字符串按 time.ParseDuration 解析为 Duration。
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var raw string
	if err := value.Decode(&raw); err != nil {
		return fmt.Errorf("invalid duration value: %w", err)
	}
	dur, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	*d = Duration(dur)
	return nil
}

// MarshalYAML 将 Duration 序列化为可读的字符串形式（如 "30s"）。
func (d Duration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

// Load 从指定路径读取配置文件，依次完成解析、默认值填充、环境变量注入与校验。
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	cfg.applyDefaults()
	cfg.expandEnv()

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// applyDefaults 为未显式配置的字段填充默认值。
func (c *Config) applyDefaults() {
	if c.Environment == "" {
		c.Environment = EnvProduction
	}
	if c.Model.Provider == "" {
		c.Model.Provider = DefaultProvider
	}
	if c.Model.Name == "" {
		c.Model.Name = DefaultModelName
	}
	if c.Model.Temperature == 0 {
		c.Model.Temperature = DefaultTemperature
	}
	for i := range c.Datasources {
		c.Datasources[i].applyDefaults()
	}
	if c.MetaCache.Dir == "" {
		c.MetaCache.Dir = DefaultMetaCacheDir
	}
	if c.MetaCache.MaxSampleValues == 0 {
		c.MetaCache.MaxSampleValues = DefaultMaxSampleValues
	}
	if c.Retry.MaxAttempts == 0 {
		c.Retry.MaxAttempts = DefaultMaxAttempts
	}
	if c.Retry.InitialBackoff == 0 {
		c.Retry.InitialBackoff = Duration(DefaultInitialBackoff)
	}
	if c.Sandbox.Timeout == 0 {
		c.Sandbox.Timeout = Duration(DefaultSandboxTimeout)
	}
	if c.Sandbox.MaxOutputBytes == 0 {
		c.Sandbox.MaxOutputBytes = DefaultMaxOutputBytes
	}
	if c.Sandbox.PidsLimit == 0 {
		c.Sandbox.PidsLimit = DefaultSandboxPidsLimit
	}
	if c.Sandbox.KeepScripts == 0 {
		c.Sandbox.KeepScripts = DefaultSandboxKeepScripts
	}
	if c.Sandbox.ScriptDir == "" {
		c.Sandbox.ScriptDir = DefaultScriptDir
	}
	if c.Log.Dir == "" {
		c.Log.Dir = DefaultLogDir
	}
	if c.Log.Level == "" {
		c.Log.Level = DefaultLogLevel
	}
	if c.Debug.Devops.IP == "" {
		c.Debug.Devops.IP = DefaultDevopsIP
	}
	if c.Debug.Devops.Port == "" {
		c.Debug.Devops.Port = DefaultDevopsPort
	}
	if c.Server.Host == "" {
		c.Server.Host = DefaultServerHost
	}
	if c.Server.Port == "" {
		c.Server.Port = DefaultServerPort
	}
	if c.Server.StaticDir == "" {
		c.Server.StaticDir = DefaultServerStaticDir
	}
	if c.Server.DataDir == "" {
		c.Server.DataDir = DefaultServerDataDir
	}
}

// applyDefaults 为单个数据源填充缺省查询参数。
func (s *SourceConfig) applyDefaults() {
	if s.MaxRows == 0 {
		s.MaxRows = DefaultMaxRows
	}
	if s.QueryTimeout == 0 {
		s.QueryTimeout = Duration(DefaultQueryTimeout)
	}
	if s.ConnectTimeout == 0 {
		s.ConnectTimeout = Duration(DefaultConnectTimeout)
	}
	if s.ReadTimeout == 0 {
		if qt := time.Duration(s.QueryTimeout); qt > 0 {
			s.ReadTimeout = Duration(qt + DefaultReadTimeoutBuffer)
		}
	}
	if s.MaxConcurrency == 0 {
		s.MaxConcurrency = DefaultMaxConcurrency
	}
}

// expandEnv 将 APIKey 中的 ${VAR} 占位符替换为对应的环境变量值，
// 便于以环境变量方式注入密钥而无需明文写入配置文件。
func (c *Config) expandEnv() {
	c.Model.APIKey = os.Expand(c.Model.APIKey, os.Getenv)
}

// IsProduction 报告当前是否为生产环境：非 test 一律按生产处理（空值亦视为生产，
// 兼容直接构造 Config 而未走 applyDefaults 的调用方）。
func (c *Config) IsProduction() bool {
	return c.Environment != EnvTest
}

// Validate 校验配置的必填项与取值合法性。
func (c *Config) Validate() error {
	if c.Environment != "" && c.Environment != EnvProduction && c.Environment != EnvTest {
		return fmt.Errorf("environment must be %q or %q, got %q", EnvProduction, EnvTest, c.Environment)
	}
	if c.Model.APIKey == "" {
		return errors.New("model.api_key is empty (set it in config.yaml or export the env var, e.g. DEEPSEEK_API_KEY)")
	}
	if c.Model.BaseURL == "" {
		return errors.New("model.base_url is empty")
	}
	if c.Retry.MaxAttempts < 0 {
		return errors.New("retry.max_attempts must not be negative")
	}
	if err := c.Server.validate(); err != nil {
		return err
	}
	// 旧单源 datasource 块已废弃：无论 datasources 是否已配置，残留旧块都必须报错提示迁移。
	if c.Datasource != nil {
		return errors.New("datasource block is deprecated (已废弃): migrate to the datasources list with per-source name/type, see config.example.yaml")
	}
	if len(c.Datasources) == 0 {
		return errors.New("datasources is empty: configure at least one datasource")
	}
	seen := make(map[string]bool, len(c.Datasources))
	for i, ds := range c.Datasources {
		if err := ds.validate(); err != nil {
			return fmt.Errorf("datasources[%d] %q: %w", i, ds.Name, err)
		}
		if ds.ReadTimeout > 0 && ds.QueryTimeout > 0 && ds.ReadTimeout <= ds.QueryTimeout {
			return fmt.Errorf("datasources[%d] %q: read_timeout (%s) must be greater than query_timeout (%s)", i, ds.Name, time.Duration(ds.ReadTimeout), time.Duration(ds.QueryTimeout))
		}
		if seen[ds.Name] {
			return fmt.Errorf("datasource name %q is duplicated", ds.Name)
		}
		seen[ds.Name] = true
	}
	return nil
}

// validate 校验单个数据源配置。
func (s *SourceConfig) validate() error {
	if s.Name == "" {
		return errors.New("name is required")
	}
	if strings.Contains(s.Name, ".") {
		return errors.New("name must not contain '.' (it conflicts with qualified table name <source>.<schema>.<table>)")
	}
	if !SupportedSourceTypes[s.Type] {
		return fmt.Errorf("unsupported type %q (supported: %s, %s, %s, %s, %s)", s.Type, TypeMySQL, TypePostgres, TypeClickHouse, TypeOracle, TypeSQLServer)
	}
	if s.DSN == "" {
		return errors.New("dsn is required")
	}
	if s.WhitelistMode && len(s.IncludeTables) == 0 {
		return errors.New("whitelist_mode is true but include_tables is empty (a whitelist needs at least one entry)")
	}
	for _, entry := range s.IncludeTables {
		if err := validateWhitelistEntry(entry); err != nil {
			return err
		}
	}
	return nil
}

// validateWhitelistEntry 校验白名单条目格式：schema.table / schema.* / * / 裸 table。
func validateWhitelistEntry(entry string) error {
	if entry == "" {
		return errors.New("include_tables entry is empty")
	}
	parts := strings.Split(entry, ".")
	if len(parts) > 2 {
		return fmt.Errorf("invalid include_tables entry %q (expected schema.table, schema.*, * or table)", entry)
	}
	for _, p := range parts {
		if p == "" {
			return fmt.Errorf("invalid include_tables entry %q (expected schema.table, schema.*, * or table)", entry)
		}
	}
	return nil
}

// validate 校验 server 配置：端口必须是 1-65535 的合法整数。
// 端口为空时跳过校验（缺省值由 applyDefaults 在 Load 时填充），
// 以便直接构造 Config 校验其他字段的调用不受影响。
func (s *ServerConfig) validate() error {
	if s.Port == "" {
		return nil
	}
	port, err := strconv.Atoi(s.Port)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("server.port %q is invalid: must be an integer between 1 and 65535", s.Port)
	}
	return nil
}
