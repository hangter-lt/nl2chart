// Package config 负责加载配置文件，并完成默认值填充、环境变量注入与配置校验。
package config

import (
	"errors"
	"fmt"
	"os"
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
	// DefaultMaxConcurrency 查询默认最大并发度。
	DefaultMaxConcurrency = 4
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
)

// Config 是应用总配置，对应配置文件（如 config.yaml）的顶层结构。
type Config struct {
	// Model 大语言模型相关配置。
	Model ModelConfig `yaml:"model"`
	// Datasource 数据源相关配置。
	Datasource DatasourceConfig `yaml:"datasource"`
	// Retry 请求重试相关配置。
	Retry RetryConfig `yaml:"retry"`
	// Sandbox Python 沙箱执行相关配置。
	Sandbox SandboxConfig `yaml:"sandbox"`
	// Log 日志输出相关配置。
	Log LogConfig `yaml:"log"`
	// Debug 调试选项。
	Debug DebugConfig `yaml:"debug"`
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

// DatasourceConfig 数据源配置。
type DatasourceConfig struct {
	// Type 数据源类型（如 mysql）。
	Type string `yaml:"type"`
	// DSN 用于执行查询的数据库连接串。
	DSN string `yaml:"dsn"`
	// MetaDSN 用于读取元数据的连接串，为空时复用 DSN。
	MetaDSN string `yaml:"meta_dsn"`
	// SandboxDSN 沙箱容器内连接数据库的连接串，为空时复用 DSN。
	// 当沙箱使用默认 bridge 网络时，可通过此字段指定 host.docker.internal
	// 经宿主机端口映射访问 DB 容器。
	SandboxDSN string `yaml:"sandbox_dsn"`
	// MaxRows 单次查询返回的最大行数。
	MaxRows int `yaml:"max_rows"`
	// QueryTimeout 单次查询超时时间。
	QueryTimeout Duration `yaml:"query_timeout"`
	// MaxConcurrency 查询最大并发度。
	MaxConcurrency int `yaml:"max_concurrency"`
	// MetaCache 元数据按需加载缓存配置。
	MetaCache MetaCacheConfig `yaml:"meta_cache"`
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
	// Network 沙箱网络模式，空字符串表示默认网络（沙箱可连库取数），可填 internal（仅同网络内容器互通、禁止外网）。
	Network string `yaml:"network"`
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
	// Console 是否同时把日志镜像到控制台（stderr）。
	Console bool `yaml:"console"`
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
	if c.Model.Provider == "" {
		c.Model.Provider = DefaultProvider
	}
	if c.Model.Name == "" {
		c.Model.Name = DefaultModelName
	}
	if c.Model.Temperature == 0 {
		c.Model.Temperature = DefaultTemperature
	}
	if c.Datasource.MaxRows == 0 {
		c.Datasource.MaxRows = DefaultMaxRows
	}
	if c.Datasource.QueryTimeout == 0 {
		c.Datasource.QueryTimeout = Duration(DefaultQueryTimeout)
	}
	if c.Datasource.MaxConcurrency == 0 {
		c.Datasource.MaxConcurrency = DefaultMaxConcurrency
	}
	if c.Datasource.MetaCache.Dir == "" {
		c.Datasource.MetaCache.Dir = "./meta"
	}
	if c.Datasource.MetaCache.MaxSampleValues == 0 {
		c.Datasource.MetaCache.MaxSampleValues = 20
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
}

// expandEnv 将 APIKey 中的 ${VAR} 占位符替换为对应的环境变量值，
// 便于以环境变量方式注入密钥而无需明文写入配置文件。
func (c *Config) expandEnv() {
	c.Model.APIKey = os.Expand(c.Model.APIKey, os.Getenv)
}

// Validate 校验配置的必填项与取值合法性。
func (c *Config) Validate() error {
	if c.Model.APIKey == "" {
		return errors.New("model.api_key is empty (set it in config.yaml or export the env var, e.g. DEEPSEEK_API_KEY)")
	}
	if c.Model.BaseURL == "" {
		return errors.New("model.base_url is empty")
	}
	if c.Retry.MaxAttempts < 0 {
		return errors.New("retry.max_attempts must not be negative")
	}
	return nil
}
