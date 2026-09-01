package nodes

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"nl2chart/datasource"
	"nl2chart/guard"
)

// qualifiedTableName 渲染表的限定名 <源名>.<库名>.<表名>（如 sales_pg.public.orders）；
// 源名为空时退化为 <库名>.<表名>，兼容单源场景与旧测试数据。
func qualifiedTableName(source, schema, name string) string {
	if source != "" {
		return source + "." + schema + "." + name
	}
	return schema + "." + name
}

// formatMetadata 把数据库表元数据格式化为易读的文本摘要（表结构、列名、
// 类型与注释），供 LLM 理解可用的表与列结构。表以限定名 <源名>.<库名>.<表名> 呈现，
// 与提示词中"表全名 = 数据源名.库名.表名、data_source 取全名第一段"的契约一致。
func formatMetadata(tables []*datasource.TableMeta) string {
	if len(tables) == 0 {
		return "(no table metadata)"
	}
	var b strings.Builder
	for _, t := range tables {
		fmt.Fprintf(&b, "TABLE %s", qualifiedTableName(t.Source, t.Schema, t.Name))
		if t.Comment != "" {
			fmt.Fprintf(&b, " -- %s", t.Comment)
		}
		if t.RowCount > 0 {
			fmt.Fprintf(&b, " (~%d rows)", t.RowCount)
		}
		b.WriteString("\n")
		if t.Description != "" {
			fmt.Fprintf(&b, "  描述: %s\n", t.Description)
		}
		for _, c := range t.Columns {
			fmt.Fprintf(&b, "  - %s (%s)", c.Name, c.DataType)
			if c.IsPrimaryKey {
				b.WriteString(" [PK]")
			}
			if c.Comment != "" {
				fmt.Fprintf(&b, ": %s", c.Comment)
			}
			if len(c.EnumValues) > 0 {
				b.WriteString(" [enum: ")
				b.WriteString(formatValueList(c.EnumValues))
				b.WriteString("]")
			} else if len(c.SampleValues) > 0 {
				b.WriteString(" [values: ")
				b.WriteString(formatValueList(c.SampleValues))
				b.WriteString("]")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// formatValueList 格式化值列表：超过 10 个时截断为前 10 个并追加省略号。
func formatValueList(values []string) string {
	if len(values) > 10 {
		return strings.Join(values[:10], ", ") + "..."
	}
	return strings.Join(values, ", ")
}

// formatQA 把对话历史格式化为「序号. Q/A」的文本形式，作为通用的历史
// 文本化工具保留。
func formatQA(history []QA) string {
	if len(history) == 0 {
		return "(none)"
	}
	var b strings.Builder
	for i, qa := range history {
		fmt.Fprintf(&b, "%d. Q: %s\n   A: %s\n", i+1, qa.Question, qa.Answer)
	}
	return b.String()
}

// formatQueryResult 把查询结果格式化为 JSON 文本（列名、列类型、抽样行
// 与总行数）。为避免上下文过长，最多只保留前 maxSampleRows 行样本。
func formatQueryResult(r *datasource.QueryResult) string {
	if r == nil {
		return "(no data)"
	}
	rows := r.Rows
	const maxSampleRows = 50
	if len(rows) > maxSampleRows {
		rows = rows[:maxSampleRows]
	}
	// 复制并截断单元格，避免影响回显结果；formatQueryResult 仅用于提示词上下文。
	promptRows := make([][]any, 0, len(rows))
	for _, row := range rows {
		promptRows = append(promptRows, truncateRowCells(row))
	}
	types := make([]string, len(r.Types))
	for i, t := range r.Types {
		types[i] = string(t)
	}
	payload := map[string]any{
		"columns":     r.Columns,
		"types":       types,
		"rows":        promptRows,
		"total_count": r.TotalCount,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprintf("(failed to format query result: %v)", err)
	}
	return guard.ClampForPrompt(string(b), guard.MaxPromptDataBytes)
}

// maxPromptCellRunes 是注入提示词的单格字符串最大长度（按 rune 计）。
const maxPromptCellRunes = 256

// truncateRowCells 复制一行数据并对字符串单元格按 rune 截断，避免超长字段
// 撑爆提示词上下文。
func truncateRowCells(row []any) []any {
	out := make([]any, len(row))
	for i, v := range row {
		if s, ok := v.(string); ok {
			out[i] = truncateRunes(s, maxPromptCellRunes)
			continue
		}
		out[i] = v
	}
	return out
}

// truncateRunes 按 rune 截断字符串，超出时追加省略号。
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return string(rs[:max]) + "…"
}

// formatManifest 把表 manifest 头信息格式化为易读的文本摘要，供 clarify 阶段
// 判断意图清晰度与候选表选择使用。表以限定名 <源名>.<库名>.<表名> 呈现。输出格式：
// TABLE source.schema.table -- comment (N columns, keywords: kw1,kw2)
func formatManifest(manifests []*datasource.TableManifest) string {
	if len(manifests) == 0 {
		return "(no table manifest)"
	}
	var b strings.Builder
	for _, m := range manifests {
		fmt.Fprintf(&b, "TABLE %s", qualifiedTableName(m.Source, m.Schema, m.Name))
		if m.Comment != "" {
			fmt.Fprintf(&b, " -- %s", m.Comment)
		}
		b.WriteString(" (")
		fmt.Fprintf(&b, "%d columns", m.ColumnCount)
		if len(m.ColumnKeywords) > 0 {
			fmt.Fprintf(&b, ", keywords: %s", strings.Join(m.ColumnKeywords, ","))
		}
		b.WriteString(")\n")
		if m.Description != "" {
			fmt.Fprintf(&b, "  描述: %s\n", m.Description)
		}
	}
	return b.String()
}

// tableRefPattern 匹配 SQL 中 FROM/JOIN/INTO/UPDATE 后的表名（可选 schema 前缀），
// 支持无引号（schema.table）、反引号包裹（`sales`）以及反引号包裹的 schema.table
// （`db`.`sales`）三种形式。
// 这是一个启发式正则，不是完整的 SQL 解析器，仅用于候选表回退检测。
var tableRefPattern = regexp.MustCompile("(?i)\\b(?:FROM|JOIN|INTO|UPDATE)\\s+((?:`?[a-zA-Z_][\\w]*`?\\.)?`?[a-zA-Z_][\\w]*`?)")

// referencesNonCandidateTables 检查 SQL 是否引用了候选表集之外的表。
// 通过简单的正则匹配 FROM/JOIN/INTO/UPDATE 后的表名来判断，不是完整的 SQL 解析器。
// 候选表名匹配大小写不敏感，schema.table 形式会同时登记带前缀与不带前缀两种形式。
func referencesNonCandidateTables(sql string, candidates []string) bool {
	candidateSet := make(map[string]bool, len(candidates)*2)
	for _, c := range candidates {
		lower := strings.ToLower(c)
		candidateSet[lower] = true
		if idx := strings.LastIndex(c, "."); idx >= 0 {
			candidateSet[strings.ToLower(c[idx+1:])] = true
		}
	}

	matches := tableRefPattern.FindAllStringSubmatch(sql, -1)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		ref := match[1]
		name := ref
		if idx := strings.LastIndex(name, "."); idx >= 0 {
			name = name[idx+1:]
		}
		name = strings.ToLower(strings.Trim(name, "`"))
		if !candidateSet[name] {
			return true
		}
	}
	return false
}
