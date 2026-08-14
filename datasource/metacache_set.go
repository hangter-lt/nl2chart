package datasource

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// MetaCacheSet 实现 MetaCache 接口：聚合多个数据源的元数据缓存，
// 对外提供合并视角（所有源的表集合），供提示词组装与候选表加载使用。
// 多源下同名表通过限定名 <源名>.<库名>.<表名> 区分：
//   - GetTablesByNames 收到的限定名按第一段路由到对应源的缓存；
//   - 未限定名（裸表名 / <库>.<表>）在所有源中匹配，跨源同名表全部返回。
type MetaCacheSet struct {
	// caches 源名到其元数据缓存的映射。
	caches map[string]MetaCache
	// sourceNames 有序的源名列表（升序），保证合并结果的确定性顺序。
	sourceNames []string
}

// NewMetaCacheSet 从 源名->缓存 映射构造 MetaCacheSet。
func NewMetaCacheSet(caches map[string]MetaCache) *MetaCacheSet {
	names := make([]string, 0, len(caches))
	for n := range caches {
		names = append(names, n)
	}
	sort.Strings(names)
	return &MetaCacheSet{caches: caches, sourceNames: names}
}

// GetManifest 返回所有源的表 manifest 头信息（合并视图）。
func (s *MetaCacheSet) GetManifest(ctx context.Context) ([]*TableManifest, error) {
	if s == nil {
		return nil, nil
	}
	var out []*TableManifest
	for _, name := range s.sourceNames {
		manifests, err := s.caches[name].GetManifest(ctx)
		if err != nil {
			return nil, fmt.Errorf("metacache set: get manifest from source %q: %w", name, err)
		}
		out = append(out, manifests...)
	}
	return out, nil
}

// GetTablesByNames 按表名加载完整列结构。限定名 <源>.<库>.<表> 路由到对应源，
// 其余未限定名在所有源中匹配（跨源同名表全部返回）。匹配大小写不敏感。
func (s *MetaCacheSet) GetTablesByNames(ctx context.Context, names []string) ([]*TableMeta, error) {
	if s == nil {
		return nil, nil
	}
	grouped := make(map[string][]string)
	var unqualified []string
	for _, n := range names {
		if source, rest, ok := strings.Cut(n, "."); ok {
			if _, known := s.caches[source]; known {
				grouped[source] = append(grouped[source], rest)
				continue
			}
		}
		unqualified = append(unqualified, n)
	}

	var out []*TableMeta
	for _, name := range s.sourceNames {
		if ns, ok := grouped[name]; ok {
			tables, err := s.caches[name].GetTablesByNames(ctx, ns)
			if err != nil {
				return nil, fmt.Errorf("metacache set: get tables from source %q: %w", name, err)
			}
			out = append(out, tables...)
		}
		if len(unqualified) > 0 {
			tables, err := s.caches[name].GetTablesByNames(ctx, unqualified)
			if err != nil {
				return nil, fmt.Errorf("metacache set: get tables from source %q: %w", name, err)
			}
			out = append(out, tables...)
		}
	}
	return out, nil
}

// GetAllTables 返回所有源的全量元数据（兜底用）。
func (s *MetaCacheSet) GetAllTables(ctx context.Context) ([]*TableMeta, error) {
	if s == nil {
		return nil, nil
	}
	var out []*TableMeta
	for _, name := range s.sourceNames {
		tables, err := s.caches[name].GetAllTables(ctx)
		if err != nil {
			return nil, fmt.Errorf("metacache set: get all tables from source %q: %w", name, err)
		}
		out = append(out, tables...)
	}
	return out, nil
}

// Refresh 刷新所有源的基础缓存，聚合错误（首个错误优先返回）。
func (s *MetaCacheSet) Refresh(ctx context.Context) error {
	if s == nil {
		return nil
	}
	var firstErr error
	for _, name := range s.sourceNames {
		if err := s.caches[name].Refresh(ctx); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("metacache set: refresh source %q: %w", name, err)
			}
		}
	}
	return firstErr
}
