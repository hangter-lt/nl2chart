package nodes

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
)

// genAnalysisTestConfig 构造 gen_analysis 单测使用的配置。
func genAnalysisTestConfig(maxAttempts int) *config.Config {
	return &config.Config{
		Model: config.ModelConfig{
			Provider:    "openai-compatible",
			BaseURL:     "http://127.0.0.1:0",
			APIKey:      "fake",
			Name:        "fake",
			Temperature: 0.1,
		},
		Retry: config.RetryConfig{MaxAttempts: maxAttempts},
	}
}

// genAnalysisOutput 构造 gen_analysis 期望的 LLM 输出 JSON。
func genAnalysisOutput(script, reason string) string {
	out := struct {
		Script string `json:"script"`
		Reason string `json:"reason"`
	}{Script: script, Reason: reason}
	b, _ := json.Marshal(out)
	return string(b)
}

// TestGenAnalysisNodeSuccess 验证正常路径：生成合法分析脚本并写入 State。
func TestGenAnalysisNodeSuccess(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	var seenAll string
	n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			var sb strings.Builder
			for _, m := range msgs {
				sb.WriteString(m.Content)
			}
			seenAll = sb.String()
			return genAnalysisOutput(
				"import json\nimport pandas as pd\nwith open('/workspace/input_data.json') as f:\n    data = json.load(f)\nprint(json.dumps({'columns': ['region'], 'rows': [['华东']]}))",
				"按区域分析并输出结果 JSON",
			)
		},
	})
	if err != nil {
		t.Fatalf("NewGenAnalysis: %v", err)
	}

	st := &State{
		NL:              "各区域销售额",
		CandidateTables: []string{"sales"},
		ScriptQueries:   []ScriptQuery{sq("demo", "SELECT region, amount FROM sales")},
		ScriptInputData: []byte(`{"queries":[{"name":"q0","columns":["region","amount"],"rows":[["华东",128000]],"types":["string","number"]}]}`),
	}
	st, err = n.Invoke(context.Background(), st)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(st.Script, "import json") || !strings.Contains(st.Script, "import pandas") {
		t.Errorf("Script = %q, want stdlib+allowlist imports", st.Script)
	}
	if st.ScriptReason != "按区域分析并输出结果 JSON" {
		t.Errorf("ScriptReason = %q", st.ScriptReason)
	}
	if st.ScriptAttempts != 1 {
		t.Errorf("ScriptAttempts = %d, want 1", st.ScriptAttempts)
	}
	if !strings.Contains(seenAll, "查询结果 JSON") {
		t.Errorf("prompt should mention query results, got:\n%s", seenAll)
	}
	if !strings.Contains(seenAll, "/workspace/input_data.json") {
		t.Errorf("prompt should mention input data file, got:\n%s", seenAll)
	}
	if !strings.Contains(seenAll, "当前时间：") {
		t.Errorf("prompt should contain current time, got:\n%s", seenAll)
	}
}

// TestGenAnalysisNodeDBDriverRejectedRetries 验证脚本 import 数据库驱动时被拒绝并触发重试。
func TestGenAnalysisNodeDBDriverRejectedRetries(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	for _, script := range []string{
		"import sqlalchemy\nprint(1)",
		"from pymysql import connect\nprint(1)",
	} {
		calls := 0
		n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(1), mc, &fakeChatModel{
			script: func(_ []*schema.Message) string {
				calls++
				if calls == 1 {
					return genAnalysisOutput(script, "x")
				}
				return genAnalysisOutput("import json\nprint(1)", "ok")
			},
		})
		if err != nil {
			t.Fatalf("NewGenAnalysis: %v", err)
		}
		st := &State{NL: "查一下", ScriptQueries: []ScriptQuery{sq("demo", "SELECT 1")}, ScriptInputData: []byte("{}")}
		st, err = n.Invoke(context.Background(), st)
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		if st.ScriptAttempts != 2 {
			t.Errorf("ScriptAttempts = %d, want 2", st.ScriptAttempts)
		}
		if strings.Contains(st.Script, "sqlalchemy") || strings.Contains(st.Script, "pymysql") {
			t.Errorf("final script should not contain DB driver, got %q", st.Script)
		}
	}
}

// TestGenAnalysisNodeRejectedImportRetries 验证越界 import 被拒并携带错误重试。
func TestGenAnalysisNodeRejectedImportRetries(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	calls := 0
	n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(1), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				return genAnalysisOutput("import requests\nprint(1)", "x")
			}
			return genAnalysisOutput("import json\nimport pandas as pd\nprint(1)", "ok")
		},
	})
	if err != nil {
		t.Fatalf("NewGenAnalysis: %v", err)
	}

	st := &State{NL: "查一下", ScriptQueries: []ScriptQuery{sq("demo", "SELECT 1")}, ScriptInputData: []byte("{}")}
	st, err = n.Invoke(context.Background(), st)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.ScriptAttempts != 2 {
		t.Errorf("ScriptAttempts = %d, want 2", st.ScriptAttempts)
	}
	if strings.Contains(st.Script, "requests") {
		t.Errorf("Script should not contain rejected import, got %q", st.Script)
	}
}

// TestGenAnalysisNodeDisallowedSubprocess 验证脚本包含子进程/系统命令调用字符串时被拒绝。
func TestGenAnalysisNodeDisallowedSubprocess(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	for _, script := range []string{
		"import os\nos.system('ls')",
		"import os\nos.popen('ls')",
		"import subprocess\nsubprocess.run(['ls'])",
		"import shutil\nshutil.rmtree('/tmp/x')",
	} {
		out := genAnalysisOutput(script, "x")
		n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(0), mc, &fakeChatModel{
			script: func(_ []*schema.Message) string { return out },
		})
		if err != nil {
			t.Fatalf("NewGenAnalysis: %v", err)
		}
		st := &State{NL: "查一下", ScriptQueries: []ScriptQuery{sq("demo", "SELECT 1")}, ScriptInputData: []byte("{}")}
		if _, err := n.Invoke(context.Background(), st); err == nil {
			t.Errorf("Invoke with output %s should fail on subprocess call, got nil error", out)
		}
	}
}

// TestGenAnalysisNodeEmptyScriptFails 验证空 script 触发重试，重试成功后
// ScriptAttempts 计数正确。
func TestGenAnalysisNodeEmptyScriptFails(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	calls := 0
	n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(1), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				return genAnalysisOutput("", "ok")
			}
			return genAnalysisOutput("import json\nprint(1)", "ok")
		},
	})
	if err != nil {
		t.Fatalf("NewGenAnalysis: %v", err)
	}
	st := &State{NL: "查一下", ScriptQueries: []ScriptQuery{sq("demo", "SELECT 1")}, ScriptInputData: []byte("{}")}
	st, err = n.Invoke(context.Background(), st)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if calls != 2 {
		t.Errorf("model calls = %d, want 2", calls)
	}
	if st.ScriptAttempts != 2 {
		t.Errorf("ScriptAttempts = %d, want 2", st.ScriptAttempts)
	}
}

// TestGenAnalysisNodeMissingAllowlistFails 验证 requirements.txt 白名单缺失时构造节点失败。
func TestGenAnalysisNodeMissingAllowlistFails(t *testing.T) {
	orig := requirementsRel
	requirementsRel = filepath.Join("no", "such", "requirements.txt")
	defer func() { requirementsRel = orig }()

	_, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(0), &fakeMetaCache{tables: sampleTables()}, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return genAnalysisOutput("import json", "x")
		},
	})
	if err == nil {
		t.Fatal("NewGenAnalysis should fail when requirements.txt is missing, got nil error")
	}
}

// TestGenAnalysisNodeNilMetaCache 验证元数据缓存为 nil 时创建失败。
func TestGenAnalysisNodeNilMetaCache(t *testing.T) {
	if _, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(0), nil); err == nil {
		t.Error("NewGenAnalysis with nil meta cache should fail, got nil error")
	}
}

// TestGenAnalysisNodeInvalidInput 验证空请求、nil 状态、空 ScriptQueries 被拒绝。
func TestGenAnalysisNodeInvalidInput(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return genAnalysisOutput("import json", "x")
		},
	})
	if err != nil {
		t.Fatalf("NewGenAnalysis: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{ScriptQueries: []ScriptQuery{sq("demo", "SELECT 1")}}); err == nil {
		t.Error("Invoke with empty NL should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), &State{NL: "查一下"}); err == nil {
		t.Error("Invoke with empty ScriptQueries should fail, got nil error")
	}
}

// TestCheckImports 直接验证静态检查：标准库放行、白名单三方依赖放行、
// 数据库驱动即使在白名单内也被拒、越界 import 被拒、子进程调用字符串被拒。
func TestCheckImports(t *testing.T) {
	allowlist := map[string]bool{
		"pandas": true, "numpy": true, "sklearn": true, "sqlalchemy": true,
		"pymysql": true, "clickhouse_connect": true,
	}

	// 标准库任意 import（含带点与 __future__ 形式）放行。
	okCases := []string{
		"import json\nimport os.path\nfrom datetime import datetime\nfrom collections import Counter",
		"from __future__ import annotations\nimport sys",
		"import json\nfrom statistics import mean\nimport math\nimport io\nimport re",
	}
	for _, script := range okCases {
		if err := checkImports(script, allowlist); err != nil {
			t.Errorf("checkImports(%q) should pass stdlib imports, got %v", script, err)
		}
	}

	// 白名单三方依赖放行（含以 "." 分隔的包前缀），但数据库驱动除外。
	if err := checkImports("import numpy as np\nimport pandas as pd\nfrom sklearn.cluster import KMeans", allowlist); err != nil {
		t.Errorf("checkImports should pass allowlist imports, got %v", err)
	}

	// 数据库驱动即使在白名单内也显式被拒。
	for _, script := range []string{
		"import sqlalchemy",
		"from sqlalchemy import create_engine",
		"import pymysql",
		"import psycopg2",
		"import oracledb",
		"import clickhouse_connect",
	} {
		if err := checkImports(script, allowlist); err == nil {
			t.Errorf("checkImports(%q) should reject DB driver import", script)
		}
	}

	// 越界 import 被拒。
	for _, script := range []string{
		"import requests",
		"from flask import Flask",
		"import django",
	} {
		if err := checkImports(script, allowlist); err == nil {
			t.Errorf("checkImports(%q) should reject out-of-allowlist import", script)
		}
	}

	// 子进程/系统命令调用字符串被拒。
	for _, script := range []string{
		"import os\nos.system('ls')",
		"import os\nos.popen('ls')",
		"import subprocess",
		"import shutil",
	} {
		if err := checkImports(script, allowlist); err == nil {
			t.Errorf("checkImports(%q) should reject subprocess pattern", script)
		}
	}
}

// TestExtractTopLevelImports 验证 import 解析覆盖常见语法形式。
func TestExtractTopLevelImports(t *testing.T) {
	script := `
import json
import numpy as np, pandas as pd
from sklearn.cluster import KMeans
from os.path import join
from sqlalchemy import create_engine
import sys  # 行内注释
# import requests 不应被解析（注释行）
from . import x
from ..pkg import y
`
	got := extractTopLevelImports(script)
	want := []string{"json", "numpy", "pandas", "sklearn", "os", "sqlalchemy", "sys"}
	if len(got) != len(want) {
		t.Fatalf("extractTopLevelImports = %v, want %v", got, want)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("mods[%d] = %q, want %q (all = %v)", i, got[i], w, got)
		}
	}
}

// TestNormalizeDistName 验证 pip 分发名到 import 顶层模块名的映射。
func TestNormalizeDistName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"scikit-learn", "sklearn"},
		{"psycopg2-binary", "psycopg2"},
		{"python-dateutil", "dateutil"},
		{"clickhouse-connect", "clickhouse_connect"},
		{"SQLAlchemy", "sqlalchemy"},
		{"PyMySQL", "pymysql"},
		{"numpy", "numpy"},
		{"backports.zstd", "backports"},
	}
	for _, c := range cases {
		if got := normalizeDistName(c.in); got != c.want {
			t.Errorf("normalizeDistName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestGenAnalysisNodeHistoryPassed 验证多轮历史会传入模板提示。
func TestGenAnalysisNodeHistoryPassed(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	var seenFlat string
	n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			var sb strings.Builder
			for _, m := range msgs {
				sb.WriteString(m.Content)
			}
			seenFlat = sb.String()
			return genAnalysisOutput("import json", "ok")
		},
	})
	if err != nil {
		t.Fatalf("NewGenAnalysis: %v", err)
	}
	st := &State{
		NL:              "聚类",
		History:         []QA{{Question: "上次问了什么", Answer: "回答了聚类"}},
		ScriptQueries:   []ScriptQuery{sq("demo", "SELECT 1")},
		ScriptInputData: []byte("{}"),
	}
	if _, err := n.Invoke(context.Background(), st); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(seenFlat, "上次问了什么") || !strings.Contains(seenFlat, "回答了聚类") {
		t.Errorf("gen_analysis prompt should contain history, got:\n%s", seenFlat)
	}
}

// TestGenAnalysisNodeMarkdownOutputExtracted 验证 LLM 输出含 ```json 代码块
// 围栏时能正确剥离并解析，不触发重试。
func TestGenAnalysisNodeMarkdownOutputExtracted(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewGenAnalysis(context.Background(), genAnalysisTestConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return "```json\n" +
				genAnalysisOutput("import json\nprint(json.dumps({'columns':['a'],'rows':[[1]]}))", "md fenced output") +
				"\n```"
		},
	})
	if err != nil {
		t.Fatalf("NewGenAnalysis: %v", err)
	}
	st := &State{NL: "查一下", ScriptQueries: []ScriptQuery{sq("demo", "SELECT 1")}, ScriptInputData: []byte("{}")}
	st, err = n.Invoke(context.Background(), st)
	if err != nil {
		t.Fatalf("Invoke should succeed with md fenced output, got %v", err)
	}
	if st.ScriptAttempts != 1 {
		t.Errorf("ScriptAttempts = %d, want 1 (md fenced output must not trigger retry)", st.ScriptAttempts)
	}
	if st.ScriptReason != "md fenced output" {
		t.Errorf("ScriptReason = %q", st.ScriptReason)
	}
}
