package chart

import (
	"strings"
	"testing"
)

// validOption 构造一个对指定图表类型合法的最小 ECharts 选项
func validOption(typ string) EChartsOption {
	return EChartsOption{
		"type":  typ,
		"title": map[string]any{"text": "sales"},
		"xAxis": map[string]any{"type": "category", "data": []any{"Jan", "Feb"}},
		"yAxis": map[string]any{"type": "value"},
		"series": []any{
			map[string]any{"name": "sales", "type": typ, "data": []any{1, 2}},
		},
	}
}

// axislessOption 构造一个不含坐标轴的无轴图表选项（饼图/漏斗图/雷达图语义）
func axislessOption(typ string) EChartsOption {
	return EChartsOption{
		"type":  typ,
		"title": map[string]any{"text": "sales"},
		"series": []any{
			map[string]any{"name": "sales", "type": typ, "data": []any{1, 2}},
		},
	}
}

// TestValidateValidOptions 验证所有支持的图表类型都能通过校验
func TestValidateValidOptions(t *testing.T) {
	for _, typ := range []string{TypeBar, TypeLine, TypePie, TypeScatter, TypeFunnel, TypeRadar, TypeArea, TypeGauge, TypeCandlestick, TypeBoxplot} {
		if err := validOption(typ).Validate(); err != nil {
			t.Errorf("Validate() for type %q should be valid, got: %v", typ, err)
		}
	}
}

// TestValidateAxisVariants 验证坐标轴数组形式（多坐标轴）与字符串 title 等合法变体
func TestValidateAxisVariants(t *testing.T) {
	// 多坐标轴：xAxis/yAxis 使用数组形式
	opt := validOption(TypeBar)
	opt["xAxis"] = []any{map[string]any{"type": "category", "data": []any{"Jan", "Feb"}}}
	opt["yAxis"] = []any{
		map[string]any{"type": "value"},
		map[string]any{"type": "value"},
	}
	if err := opt.Validate(); err != nil {
		t.Errorf("Validate() with array axes should be valid, got: %v", err)
	}

	// title 使用纯字符串形式
	opt = validOption(TypeLine)
	opt["title"] = "monthly sales"
	if err := opt.Validate(); err != nil {
		t.Errorf("Validate() with string title should be valid, got: %v", err)
	}
}

// TestValidateNil 验证 nil 选项校验失败
func TestValidateNil(t *testing.T) {
	var opt EChartsOption
	if err := opt.Validate(); err == nil {
		t.Error("Validate() of nil option should fail, got nil error")
	}
}

// TestValidateMissingRequiredFields 验证缺少必填字段时校验失败，且错误信息包含字段名
func TestValidateMissingRequiredFields(t *testing.T) {
	for _, field := range requiredFields {
		opt := validOption(TypeBar)
		delete(opt, field)
		if err := opt.Validate(); err == nil {
			t.Errorf("Validate() missing field %q should fail, got nil error", field)
		} else if !strings.Contains(err.Error(), field) {
			t.Errorf("Validate() missing field %q error should mention the field, got: %v", field, err)
		}
	}
}

// TestValidateAxisTypesRequireAxes 验证有轴类型（bar/line/scatter/area/candlestick/boxplot）
// 缺少 xAxis/yAxis 时校验失败，且错误信息包含字段名
func TestValidateAxisTypesRequireAxes(t *testing.T) {
	for _, typ := range []string{TypeBar, TypeLine, TypeScatter, TypeArea, TypeCandlestick, TypeBoxplot} {
		for _, field := range []string{"xAxis", "yAxis"} {
			opt := validOption(typ)
			delete(opt, field)
			if err := opt.Validate(); err == nil {
				t.Errorf("Validate() type %q missing %q should fail, got nil error", typ, field)
			} else if !strings.Contains(err.Error(), field) {
				t.Errorf("Validate() type %q missing %q error should mention the field, got: %v", typ, field, err)
			}
		}
	}
}

// TestValidateAxislessTypesWithoutAxes 验证无轴类型（pie/funnel/radar/gauge）
// 省略 xAxis/yAxis 时校验通过
func TestValidateAxislessTypesWithoutAxes(t *testing.T) {
	for _, typ := range []string{TypePie, TypeFunnel, TypeRadar, TypeGauge} {
		if err := axislessOption(typ).Validate(); err != nil {
			t.Errorf("Validate() for axisless type %q without axes should be valid, got: %v", typ, err)
		}
	}
}

// TestValidateAxislessTypesWithAxes 验证无轴类型显式提供合法坐标轴时仍校验通过
func TestValidateAxislessTypesWithAxes(t *testing.T) {
	for _, typ := range []string{TypePie, TypeFunnel, TypeRadar, TypeGauge} {
		opt := axislessOption(typ)
		opt["xAxis"] = map[string]any{"type": "category", "data": []any{"Jan", "Feb"}}
		opt["yAxis"] = map[string]any{"type": "value"}
		if err := opt.Validate(); err != nil {
			t.Errorf("Validate() for axisless type %q with axes should be valid, got: %v", typ, err)
		}
	}
}

// TestValidateAxislessTypesInvalidAxes 验证无轴类型显式提供非法坐标轴时仍被拒绝
func TestValidateAxislessTypesInvalidAxes(t *testing.T) {
	for _, typ := range []string{TypePie, TypeFunnel, TypeRadar, TypeGauge} {
		for _, field := range []string{"xAxis", "yAxis"} {
			for _, v := range []any{nil, "", 42, []any{}} {
				opt := axislessOption(typ)
				opt[field] = v
				if err := opt.Validate(); err == nil {
					t.Errorf("Validate() for axisless type %q with %s=%v should fail, got nil error", typ, field, v)
				}
			}
		}
	}
}

// TestValidateInvalidType 验证不支持的图表类型与非字符串类型被拒绝
func TestValidateInvalidType(t *testing.T) {
	opt := validOption(TypeBar)
	opt["type"] = "pie3d"
	if err := opt.Validate(); err == nil {
		t.Error("Validate() with unsupported type should fail, got nil error")
	}

	opt = validOption(TypeBar)
	opt["type"] = 42
	if err := opt.Validate(); err == nil {
		t.Error("Validate() with non-string type should fail, got nil error")
	}
}

// TestValidateInvalidTitle 验证非法 title（空字符串、空对象、非字符串类型等）被拒绝
func TestValidateInvalidTitle(t *testing.T) {
	cases := []map[string]any{
		{"title": ""},
		{"title": map[string]any{}},
		{"title": 42},
		{"title": []any{"a"}},
	}
	for _, override := range cases {
		opt := validOption(TypeBar)
		for k, v := range override {
			opt[k] = v
		}
		if err := opt.Validate(); err == nil {
			t.Errorf("Validate() with title %v should fail, got nil error", override["title"])
		}
	}
}

// TestValidateInvalidAxis 验证非法 xAxis/yAxis（空、nil、类型错误等）被拒绝
func TestValidateInvalidAxis(t *testing.T) {
	for _, field := range []string{"xAxis", "yAxis"} {
		for _, v := range []any{nil, "", 42, []any{}} {
			opt := validOption(TypeBar)
			opt[field] = v
			if err := opt.Validate(); err == nil {
				t.Errorf("Validate() with %s=%v should fail, got nil error", field, v)
			}
		}
	}
}

// TestValidateInvalidSeries 验证非法 series（空、nil、类型错误等）被拒绝
func TestValidateInvalidSeries(t *testing.T) {
	for _, v := range []any{nil, "", map[string]any{}, []any{}, 42} {
		opt := validOption(TypeBar)
		opt["series"] = v
		if err := opt.Validate(); err == nil {
			t.Errorf("Validate() with series=%v should fail, got nil error", v)
		}
	}
}

// TestNormalizeLegend 验证图例位置归一化：顶部定位被替换为底部，且不破坏其余字段
func TestNormalizeLegend(t *testing.T) {
	opt := validOption(TypeBar)
	opt["legend"] = map[string]any{"data": []any{"sales"}, "top": 10, "left": "center"}
	opt.NormalizeLegend()

	leg, ok := opt["legend"].(map[string]any)
	if !ok {
		t.Fatalf("legend = %v, want map", opt["legend"])
	}
	for _, field := range []string{"top", "left", "right", "x", "y"} {
		if _, exists := leg[field]; exists {
			t.Errorf("legend %q should be removed, got %v", field, leg)
		}
	}
	if leg["bottom"] != 0 {
		t.Errorf("legend bottom = %v, want 0", leg["bottom"])
	}
	if _, ok := leg["data"]; !ok {
		t.Errorf("legend data should be preserved, got %v", leg)
	}
}

// TestNormalizeLegendNop 验证无图例或图例非对象时归一化为无操作
func TestNormalizeLegendNop(t *testing.T) {
	opt := validOption(TypeBar)
	opt.NormalizeLegend()
	if _, ok := opt["legend"]; ok {
		t.Errorf("legend should not be created, got %v", opt["legend"])
	}

	opt["legend"] = []any{"sales"}
	opt.NormalizeLegend()
	if _, ok := opt["legend"].([]any); !ok {
		t.Errorf("legend should remain untouched, got %v", opt["legend"])
	}
}
