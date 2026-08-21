package datasource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"nl2chart/config"
)

// Source 是运行时数据源实例：由配置构建，聚合元数据提供者、查询执行器、
// 默认 schema 与可选白名单。查询执行器在白名单模式下会被 WhitelistExecutor 包装。
type Source struct {
	// Name 数据源名称（SourceConfig.Name），查询路由与限定表名的第一段。
	Name string
	// Type 数据源类型：mysql / postgres / clickhouse / oracle / sqlserver。
	Type string
	// Meta 元数据提供者（TableMeta.Source 已按源名填充）。
	Meta MetaProvider
	// Exec 查询执行器（白名单模式下为 WhitelistExecutor 包装实例）。
	Exec Executor
	// Schema 默认库名（从 DSN 解析），裸表名引用的默认 schema。
	Schema string
	// Whitelist 白名单匹配器；nil 或 Empty 表示未开启白名单模式。
	Whitelist *Whitelist
}

// WhitelistEnabled 报告该数据源是否开启了白名单模式。
func (s *Source) WhitelistEnabled() bool {
	return s != nil && s.Whitelist != nil && !s.Whitelist.Empty()
}

// Close 释放数据源底层资源（连接池等）。
func (s *Source) Close() error {
	if s == nil {
		return nil
	}
	if c, ok := s.Meta.(interface{ Close() error }); ok {
		return c.Close()
	}
	if c, ok := s.Exec.(interface{ Close() error }); ok {
		return c.Close()
	}
	return nil
}

// Registry 管理全部已载入的数据源，提供按名称路由查询与全局关闭能力。
// 无默认数据源：所有数据源平等参与，查询必须显式声明目标源。
type Registry struct {
	sources map[string]*Source
}

// NewRegistry 创建一个空注册表，随后通过 Add 逐源注册。
func NewRegistry() *Registry {
	return &Registry{sources: make(map[string]*Source)}
}

// Add 注册一个数据源；同名源重复注册返回错误。
func (r *Registry) Add(s *Source) error {
	if r == nil {
		return errors.New("registry is nil")
	}
	if s == nil || s.Name == "" {
		return errors.New("registry: source name is required")
	}
	if _, exists := r.sources[s.Name]; exists {
		return fmt.Errorf("registry: datasource %q already registered", s.Name)
	}
	r.sources[s.Name] = s
	return nil
}

// Get 按名称取回数据源；未注册返回 nil。
func (r *Registry) Get(name string) *Source {
	if r == nil {
		return nil
	}
	return r.sources[name]
}

// Names 返回已注册数据源名称的有序列表，便于确定性的提示词组装与日志输出。
func (r *Registry) Names() []string {
	if r == nil {
		return nil
	}
	names := make([]string, 0, len(r.sources))
	for n := range r.sources {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Len 返回已注册数据源数量。
func (r *Registry) Len() int {
	if r == nil {
		return 0
	}
	return len(r.sources)
}

// Close 关闭全部数据源，聚合所有关闭错误。
func (r *Registry) Close() error {
	if r == nil {
		return nil
	}
	var firstErr error
	for name, s := range r.sources {
		if err := s.Close(); err != nil {
			slog.Warn("registry: close datasource failed", slog.String("name", name), slog.Any("err", err))
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// NewSource 根据数据源配置构建运行时数据源实例，包括：
//   - 按类型实例化方言数据源（MetaProvider + Executor）；
//   - 白名单模式下将 Executor 包装为 WhitelistExecutor（执行期表引用强制校验）；
//   - 元数据侧由 MetaCache 在加载时做白名单收敛（MetaCacheSet 构造阶段）。
// environment 为 config.EnvProduction / config.EnvTest：production（含空值）时
// 会运行时探测数据库账号是否只读，检测到写权限即返回错误（禁止使用）。
func NewSource(cfg *config.SourceConfig, environment string) (*Source, error) {
	if cfg == nil {
		return nil, errors.New("datasource: config is nil")
	}
	var (
		src *Source
		err error
	)
	switch cfg.Type {
	case config.TypeMySQL:
		src, err = newMySQLSource(cfg)
	case config.TypePostgres:
		src, err = newPostgresSource(cfg)
	case config.TypeClickHouse:
		src, err = newClickHouseSource(cfg)
	case config.TypeOracle:
		src, err = newOracleSource(cfg)
	case config.TypeSQLServer:
		src, err = newSQLServerSource(cfg)
	default:
		return nil, fmt.Errorf("datasource: unsupported type %q", cfg.Type)
	}
	if err != nil {
		return nil, err
	}

	// 生产环境（非 test）强制只读账号：初始化时探测写权限，命中即启动失败。
	if environment != config.EnvTest {
		v, ok := src.Meta.(ReadOnlyVerifier)
		if !ok {
			return nil, fmt.Errorf("datasource %q: production environment requires read-only verification but type does not support it", cfg.Name)
		}
		if err := v.VerifyReadOnly(context.Background()); err != nil {
			return nil, fmt.Errorf("datasource %q: production environment requires a read-only database account: %w", cfg.Name, err)
		}
	}
	return src, nil
}

// buildSource 组装 Source 的公共骨架：解析白名单并包装执行器。
func buildSource(cfg *config.SourceConfig, provider MetaProvider, executor Executor, schema string) (*Source, error) {
	var wl *Whitelist
	if cfg.WhitelistMode {
		w, err := NewWhitelist(cfg.IncludeTables)
		if err != nil {
			return nil, fmt.Errorf("datasource %q: %w", cfg.Name, err)
		}
		wl = w
		executor = &WhitelistExecutor{inner: executor, whitelist: wl, defaultSchema: schema}
	}
	return &Source{
		Name:      cfg.Name,
		Type:      cfg.Type,
		Meta:      provider,
		Exec:      executor,
		Schema:    schema,
		Whitelist: wl,
	}, nil
}
