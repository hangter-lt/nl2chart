package datasource

import (
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// TestNormalizeDSN 验证 DSN 归一化强制开启 ParseTime
func TestNormalizeDSN(t *testing.T) {
	cases := []struct {
		name string
		dsn  string
	}{
		{name: "plain dsn", dsn: "user:pass@tcp(127.0.0.1:3306)/sales?charset=utf8mb4"},
		{name: "dsn without params", dsn: "user:pass@tcp(127.0.0.1:3306)/sales"},
		{name: "parse_time already on", dsn: "user:pass@tcp(127.0.0.1:3306)/sales?parseTime=true"},
		{name: "parse_time explicitly off", dsn: "user:pass@tcp(127.0.0.1:3306)/sales?parseTime=false"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := normalizeDSN(c.dsn, 0, 0)
			if err != nil {
				t.Fatalf("normalizeDSN(%q): %v", c.dsn, err)
			}
			parsed, err := mysql.ParseDSN(got)
			if err != nil {
				t.Fatalf("re-parse normalized DSN %q: %v", got, err)
			}
			if !parsed.ParseTime {
				t.Errorf("normalizeDSN(%q) = %q, ParseTime should be true", c.dsn, got)
			}
			if parsed.DBName != "sales" {
				t.Errorf("normalizeDSN(%q) DBName = %q, want %q", c.dsn, parsed.DBName, "sales")
			}
		})
	}
}

// TestNormalizeDSNInvalid 验证非法 DSN 返回错误
func TestNormalizeDSNInvalid(t *testing.T) {
	for _, dsn := range []string{"user:pass@tcp(localhost:3306)", "://not-a-dsn"} {
		if _, err := normalizeDSN(dsn, 0, 0); err == nil {
			t.Errorf("normalizeDSN(%q) should fail, got nil error", dsn)
		}
	}
}

// TestNormalizeDSNTimeout 验证建立连接与网络读写超时被写入 DSN。
func TestNormalizeDSNTimeout(t *testing.T) {
	got, err := normalizeDSN("user:pass@tcp(127.0.0.1:3306)/sales", 2*time.Second, 7*time.Second)
	if err != nil {
		t.Fatalf("normalizeDSN: %v", err)
	}
	parsed, err := mysql.ParseDSN(got)
	if err != nil {
		t.Fatalf("re-parse normalized DSN %q: %v", got, err)
	}
	if parsed.Timeout != 2*time.Second {
		t.Errorf("Timeout = %v, want 2s", parsed.Timeout)
	}
	if parsed.ReadTimeout != 7*time.Second {
		t.Errorf("ReadTimeout = %v, want 7s", parsed.ReadTimeout)
	}
	if parsed.WriteTimeout != 7*time.Second {
		t.Errorf("WriteTimeout = %v, want 7s", parsed.WriteTimeout)
	}
}

// TestNormalizeValue 验证查询结果值被归一化为稳定的 Go 类型
func TestNormalizeValue(t *testing.T) {
	cases := []struct {
		in   any
		want any
	}{
		{in: []byte("abc"), want: "abc"},
		{in: int(5), want: int64(5)},
		{in: int32(5), want: int64(5)},
		{in: float32(1.5), want: float64(1.5)},
		{in: "plain", want: "plain"},
		{in: int64(9), want: int64(9)},
		{in: float64(2.5), want: float64(2.5)},
		{in: true, want: true},
		{in: nil, want: nil},
		{in: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), want: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
	}
	for _, c := range cases {
		if got := normalizeValue(c.in); got != c.want {
			t.Errorf("normalizeValue(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}
