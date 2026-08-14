package pipeline

import "nl2chart/datasource"

// buildTableData 把查询结果确定性映射为表格输出负载 TableData，
// 列类型转换为字符串形式，行数据原样透传。
func buildTableData(r *datasource.QueryResult) *TableData {
	if r == nil {
		return nil
	}
	types := make([]string, len(r.Types))
	for i, t := range r.Types {
		types[i] = string(t)
	}
	return &TableData{
		Columns:    r.Columns,
		Types:      types,
		Rows:       r.Rows,
		TotalCount: r.TotalCount,
		Truncated:  r.Truncated,
	}
}

// buildRaw 把查询结果提取为直接展示结果：
//   - 单行单列 → 该列的单个值；
//   - 单行多列 → map[列名]值；
//   - 多行 → 按列名映射的对象数组。
//
// 结果为空时返回空数组，避免输出 nil 导致前端渲染异常。
func buildRaw(r *datasource.QueryResult) any {
	if r == nil || len(r.Columns) == 0 {
		return []any{}
	}
	if len(r.Rows) == 0 {
		return []any{}
	}
	if len(r.Rows) == 1 {
		row := r.Rows[0]
		if len(row) == 1 && len(r.Columns) == 1 {
			return row[0]
		}
		m := make(map[string]any, len(r.Columns))
		for i, c := range r.Columns {
			m[c] = rowValue(row, i)
		}
		return m
	}
	objs := make([]map[string]any, 0, len(r.Rows))
	for _, row := range r.Rows {
		m := make(map[string]any, len(r.Columns))
		for i, c := range r.Columns {
			m[c] = rowValue(row, i)
		}
		objs = append(objs, m)
	}
	return objs
}

// rowValue 安全读取行中第 i 列的值：行长度不足时返回 nil，避免越界。
func rowValue(row []any, i int) any {
	if i < 0 || i >= len(row) {
		return nil
	}
	return row[i]
}
