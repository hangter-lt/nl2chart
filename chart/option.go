// Package chart 定义 ECharts 图表的配置类型与合法性校验逻辑。
package chart

import (
	"errors"
	"fmt"
)

// EChartsOption 是 ECharts 图表配置对象的通用映射结构。
type EChartsOption map[string]any

const (
	// TypeBar 柱状图。
	TypeBar = "bar"
	// TypeLine 折线图。
	TypeLine = "line"
	// TypePie 饼图。
	TypePie = "pie"
	// TypeScatter 散点图。
	TypeScatter = "scatter"
	// TypeFunnel 漏斗图。
	TypeFunnel = "funnel"
	// TypeRadar 雷达图。
	TypeRadar = "radar"
	// TypeArea 面积图。
	TypeArea = "area"
	// TypeGauge 仪表盘。
	TypeGauge = "gauge"
	// TypeCandlestick K 线图。
	TypeCandlestick = "candlestick"
	// TypeBoxplot 箱线图。
	TypeBoxplot = "boxplot"
)

// validTypes 记录所有受支持的图表类型。
var validTypes = map[string]bool{
	TypeBar:         true,
	TypeLine:        true,
	TypePie:         true,
	TypeScatter:     true,
	TypeFunnel:      true,
	TypeRadar:       true,
	TypeArea:        true,
	TypeGauge:       true,
	TypeCandlestick: true,
	TypeBoxplot:     true,
}

// requiredFields 是所有合法 option 必须包含的字段。
var requiredFields = []string{"type", "title", "series"}

// axisLessTypes 是语义上无需坐标轴的图表类型，xAxis/yAxis 可省略。
var axisLessTypes = map[string]bool{
	TypePie:    true,
	TypeFunnel: true,
	TypeRadar:  true,
	TypeGauge:  true,
}

// Validate 校验 option 的完整性：必需字段是否存在、图表类型是否受支持，
// 以及 title/xAxis/yAxis/series 各字段的取值是否合法。
// 饼图/漏斗图/雷达图/仪表盘等无轴类型可省略 xAxis/yAxis；其余类型必须包含，
// 且任一类型显式提供坐标轴时其取值仍需合法。
func (o EChartsOption) Validate() error {
	if o == nil {
		return errors.New("option is nil")
	}

	for _, field := range requiredFields {
		if _, ok := o[field]; !ok {
			return fmt.Errorf("option missing required field %q", field)
		}
	}

	chartType, ok := o["type"].(string)
	if !ok {
		return errors.New("option field \"type\" must be a string")
	}
	if !validTypes[chartType] {
		return fmt.Errorf("option field \"type\" %q is not supported (valid: bar/line/pie/scatter/funnel/radar/area/gauge/candlestick/boxplot)", chartType)
	}

	if err := validateTitle(o["title"]); err != nil {
		return err
	}
	if !axisLessTypes[chartType] {
		for _, field := range []string{"xAxis", "yAxis"} {
			if _, ok := o[field]; !ok {
				return fmt.Errorf("option missing required field %q", field)
			}
		}
	}
	for _, field := range []string{"xAxis", "yAxis"} {
		if v, ok := o[field]; ok {
			if err := validateAxis(field, v); err != nil {
				return err
			}
		}
	}
	if err := validateSeries(o["series"]); err != nil {
		return err
	}

	return nil
}

// validateTitle 校验 title 字段：必须是非空字符串或非空对象。
func validateTitle(v any) error {
	if v == nil {
		return errors.New("option field \"title\" must not be empty")
	}
	switch t := v.(type) {
	case string:
		if t == "" {
			return errors.New("option field \"title\" must not be empty")
		}
	case map[string]any:
		if len(t) == 0 {
			return errors.New("option field \"title\" must not be empty")
		}
	default:
		return fmt.Errorf("option field \"title\" must be a string or object, got %T", v)
	}
	return nil
}

// validateAxis 校验 xAxis/yAxis 字段：必须是非空对象或非空数组。
func validateAxis(field string, v any) error {
	if v == nil {
		return fmt.Errorf("option field %q must not be empty", field)
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			return fmt.Errorf("option field %q must not be empty", field)
		}
	case []any:
		if len(t) == 0 {
			return fmt.Errorf("option field %q must not be empty", field)
		}
	default:
		return fmt.Errorf("option field %q must be an object or array, got %T", field, v)
	}
	return nil
}

// validateSeries 校验 series 字段：必须是非空数组。
func validateSeries(v any) error {
	series, ok := v.([]any)
	if !ok {
		return fmt.Errorf("option field \"series\" must be an array, got %T", v)
	}
	if len(series) == 0 {
		return errors.New("option field \"series\" must not be empty")
	}
	return nil
}

// NormalizeLegend 归一化图例位置：将已有图例固定到底部，避免图例置于
// 顶部时遮挡图表主体；option 未配置图例或图例不是对象时不做改动。
func (o EChartsOption) NormalizeLegend() {
	leg, ok := o["legend"]
	if !ok {
		return
	}
	l, ok := leg.(map[string]any)
	if !ok {
		return
	}
	delete(l, "top")
	delete(l, "left")
	delete(l, "right")
	delete(l, "x")
	delete(l, "y")
	l["bottom"] = 0
}
