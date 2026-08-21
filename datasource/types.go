// Package datasource 定义数据源抽象层：统一的数据查询结果、表结构元数据，
// 以及查询执行器与元数据提供者的接口，供上层业务（SQL 生成、图表生成）使用。
package datasource

import "context"

// ColumnType 表示查询结果中一列的通用数据类型分类。
type ColumnType string

const (
	// ColumnTypeString 字符串类型（字符、文本、JSON、二进制、几何等）。
	ColumnTypeString ColumnType = "string"
	// ColumnTypeNumber 数值类型（整数、浮点、十进制、位类型等）。
	ColumnTypeNumber ColumnType = "number"
	// ColumnTypeBoolean 布尔类型（BOOL/BOOLEAN 以及 BIT(1)/TINYINT(1) 等单比特列）。
	ColumnTypeBoolean ColumnType = "boolean"
	// ColumnTypeTime 时间类型（DATE/DATETIME/TIMESTAMP/TIME）。
	ColumnTypeTime ColumnType = "time"
	// ColumnTypeUnknown 无法识别的数据类型。
	ColumnTypeUnknown ColumnType = "unknown"
)

// QueryResult 封装一次查询的结果：列名、行数据、列类型以及总行数。
type QueryResult struct {
	// Columns 结果集的列名列表。
	Columns []string `json:"columns"`
	// Rows 结果集的数据行，每行是与列一一对应的值切片。
	Rows [][]any `json:"rows"`
	// Types 每列对应的数据类型分类，与 Columns 一一对应。
	Types []ColumnType `json:"types"`
	// TotalCount 查询返回的行数（超过上限时等于上限值）。
	TotalCount int64 `json:"total_count"`
	// Truncated 表示结果是否因超过最大行数而被截断。
	Truncated bool `json:"truncated,omitempty"`
}

// TableMeta 描述一张表的元数据信息。
type TableMeta struct {
	// Source 表所属的数据源名称（对应 SourceConfig.Name），用于跨源区分同名表。
	Source string `json:"source,omitempty"`
	// Schema 表所属的库（schema）名称。
	Schema string `json:"schema"`
	// Name 表名。
	Name string `json:"name"`
	// Comment 表注释。
	Comment string `json:"comment,omitempty"`
	// Columns 该表的列元数据列表。
	Columns []*ColumnMeta `json:"columns"`
	// RowCount 表行数估算（information_schema.TABLES.TABLE_ROWS），0 表示未知。
	RowCount int64 `json:"row_count,omitempty"`
	// Description LLM 生成的表描述文本，综合表名、注释与列信息生成，
	// 适合 agent 理解表的用途与关键字段。缓存命中时从文件加载，无需重复生成。
	Description string `json:"description,omitempty"`
}

// ColumnMeta 描述一个列（字段）的元数据信息。
type ColumnMeta struct {
	// Name 列名。
	Name string `json:"name"`
	// DataType 数据库原始的数据类型（如 varchar、int）。
	DataType string `json:"data_type"`
	// ColumnType 归一化后的通用数据类型分类。
	ColumnType ColumnType `json:"column_type"`
	// Nullable 该列是否允许为空。
	Nullable bool `json:"nullable"`
	// Comment 列注释。
	Comment string `json:"comment,omitempty"`
	// EnumValues ENUM/SET 类型的定义值（从 COLUMN_TYPE 解析），如 ["active","inactive"]。
	EnumValues []string `json:"enum_values,omitempty"`
	// SampleValues 低基数列的采样去重值（SELECT DISTINCT），用于丰富分类列描述。
	SampleValues []string `json:"sample_values,omitempty"`
	// IsPrimaryKey 是否为主键（COLUMN_KEY='PRI'）。
	IsPrimaryKey bool `json:"is_primary_key,omitempty"`
}

// MetaProvider 提供获取数据表元数据的能力。
type MetaProvider interface {
	// GetTables 返回数据源下所有表（含列信息）的元数据列表。
	GetTables(ctx context.Context) ([]*TableMeta, error)
}

// CategorySampler 是可选能力：对低基数列采样实际去重值，丰富列描述。
// MetaProvider 可选择实现此接口以支持分类列采样。
type CategorySampler interface {
	// SampleCategoryValues 对 tables 中的候选列执行 SELECT DISTINCT 采样，
	// 将结果写入对应列的 SampleValues 字段。maxValues 限制采样的最大去重值数量。
	SampleCategoryValues(ctx context.Context, tables []*TableMeta, maxValues int) error
}

// TableEnricher 是可选能力：为表生成 LLM 描述文本，丰富表级元数据。
// MetaProvider 可选择实现此接口，或由外部注入独立的 enricher。
type TableEnricher interface {
	// EnrichTables 为 tables 中 Description 为空的表生成描述文本，
	// 已有描述的表跳过（缓存命中场景）。生成失败的单张表不阻塞整体。
	EnrichTables(ctx context.Context, tables []*TableMeta) error
}

// Executor 提供执行只读查询并返回结构化结果的能力。
type Executor interface {
	// Query 执行一条 SQL 查询并返回查询结果。
	Query(ctx context.Context, sql string) (*QueryResult, error)
}

// ReadOnlyVerifier 提供运行时只读权限探测能力。生产环境下数据源初始化时调用，
// 若探测到数据库账号具备写/编辑权限则返回错误（初始化失败，禁止使用该数据源）。
type ReadOnlyVerifier interface {
	// VerifyReadOnly 探测当前连接账号是否只读，检测到写权限时返回错误。
	VerifyReadOnly(ctx context.Context) error
}

// TableManifest 是表的轻量级头信息，用于 clarify 阶段判断意图清晰度与候选表选择，
// 不包含完整列结构以减少 token 消耗。
type TableManifest struct {
	// Source 表所属的数据源名称（对应 SourceConfig.Name）。
	Source string `json:"source,omitempty"`
	// Schema 表所属的库（schema）名称。
	Schema string `json:"schema"`
	// Name 表名。
	Name string `json:"name"`
	// Comment 表注释。
	Comment string `json:"comment,omitempty"`
	// ColumnCount 表的列数，用于评估表规模。
	ColumnCount int `json:"column_count"`
	// ColumnKeywords 从列注释中聚合得到的关键词列表，辅助候选表选择。
	ColumnKeywords []string `json:"column_keywords,omitempty"`
	// Description LLM 生成的表描述文本（与 TableMeta.Description 同源），
	// 供 clarify 阶段在不加载完整列结构的情况下理解表用途。
	Description string `json:"description,omitempty"`
}

// MetaCache 提供按需加载元数据的能力：manifest 头信息用于意图澄清阶段，
// 完整列结构按表名加载用于 SQL 生成阶段，全量加载用于兜底回退。
type MetaCache interface {
	// GetManifest 返回所有表的 manifest 头信息（不含完整列结构）。
	GetManifest(ctx context.Context) ([]*TableManifest, error)
	// GetTablesByNames 按表名加载完整列结构；不存在的表名被跳过，不报错。
	GetTablesByNames(ctx context.Context, names []string) ([]*TableMeta, error)
	// GetAllTables 返回全量元数据（兜底用）。
	GetAllTables(ctx context.Context) ([]*TableMeta, error)
	// Refresh 无条件从数据库重新拉取全量元数据并覆盖缓存文件。
	Refresh(ctx context.Context) error
}
