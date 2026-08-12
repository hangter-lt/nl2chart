package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"nl2chart/config"
	"nl2chart/datasource"
)

// TestParseSandboxOutput 验证 stdout 结果 JSON 归一化为 QueryResult：
// types 缺省时按值推断（number 区分 int/float、boolean、time、string），
// columns/rows 必填，非法输出（解析失败、字段缺失、行列不齐、类型非法）报错。
func TestParseSandboxOutput(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantCol []string
		wantRow [][]any
		wantTyp []datasource.ColumnType
		wantErr bool
	}{
		{
			name:    "types inferred from values",
			in:      `{"columns":["name","amount","active","created_at"],"rows":[["Alice",100,true,"2026-08-11 12:00:00"],["Bob",12.5,false,"2026-08-11T12:00:00Z"],["Carol",null,null,"2026-08-11 13:00:00"]]}`,
			wantCol: []string{"name", "amount", "active", "created_at"},
			wantRow: [][]any{
				{"Alice", int64(100), true, "2026-08-11 12:00:00"},
				{"Bob", 12.5, false, "2026-08-11T12:00:00Z"},
				{"Carol", nil, nil, "2026-08-11 13:00:00"},
			},
			wantTyp: []datasource.ColumnType{"string", "number", "boolean", "time"},
		},
		{
			name:    "int and float are both number",
			in:      `{"columns":["a","b","c"],"rows":[[10,-3,1.5]]}`,
			wantCol: []string{"a", "b", "c"},
			wantRow: [][]any{{int64(10), int64(-3), 1.5}},
			wantTyp: []datasource.ColumnType{"number", "number", "number"},
		},
		{
			name:    "exponent number becomes float",
			in:      `{"columns":["a"],"rows":[[1e3]]}`,
			wantCol: []string{"a"},
			wantRow: [][]any{{float64(1000)}},
			wantTyp: []datasource.ColumnType{"number"},
		},
		{
			name:    "explicit types",
			in:      `{"columns":["a","b"],"rows":[[1,"x"]],"types":["number","string"]}`,
			wantCol: []string{"a", "b"},
			wantRow: [][]any{{int64(1), "x"}},
			wantTyp: []datasource.ColumnType{"number", "string"},
		},
		{
			name:    "date only is string",
			in:      `{"columns":["d"],"rows":[["2026-08-11"]]}`,
			wantCol: []string{"d"},
			wantRow: [][]any{{"2026-08-11"}},
			wantTyp: []datasource.ColumnType{"string"},
		},
		{
			name:    "empty rows allowed",
			in:      `{"columns":["a"],"rows":[]}`,
			wantCol: []string{"a"},
			wantRow: [][]any{},
			wantTyp: []datasource.ColumnType{"string"},
		},
		{name: "empty output", in: ``, wantErr: true},
		{name: "invalid json", in: `not json`, wantErr: true},
		{name: "missing columns", in: `{"rows":[["a"]]}`, wantErr: true},
		{name: "missing rows", in: `{"columns":["a"]}`, wantErr: true},
		{name: "row width mismatch", in: `{"columns":["a","b"],"rows":[["x"]]}`, wantErr: true},
		{name: "types length mismatch", in: `{"columns":["a"],"rows":[[1]],"types":["number","string"]}`, wantErr: true},
		{name: "unknown type", in: `{"columns":["a"],"rows":[[1]],"types":["datetime"]}`, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseSandboxOutput([]byte(c.in))
			if c.wantErr {
				if err == nil {
					t.Fatalf("parseSandboxOutput(%q) should fail, got %+v", c.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseSandboxOutput(%q): %v", c.in, err)
			}
			if !reflect.DeepEqual(got.Columns, c.wantCol) {
				t.Errorf("columns = %v, want %v", got.Columns, c.wantCol)
			}
			if !reflect.DeepEqual(got.Rows, c.wantRow) {
				t.Errorf("rows = %#v, want %#v", got.Rows, c.wantRow)
			}
			if !reflect.DeepEqual(got.Types, c.wantTyp) {
				t.Errorf("types = %v, want %v", got.Types, c.wantTyp)
			}
			if got.TotalCount != int64(len(c.wantRow)) {
				t.Errorf("total_count = %d, want %d", got.TotalCount, len(c.wantRow))
			}
		})
	}
}

// TestBuildRunArgs 验证 docker run 参数组装：加固参数、内存/CPU 限制、
// 强制断网（--network none）与镜像入口参数；--rm 自动清理容器；不再注入
// DB_PASSWORD/DB_DSN 环境变量，运行目录以绝对路径+正斜杠形式只读挂载到
// /workspace（容器内路径固定为 /workspace/script.py）。
func TestBuildRunArgs(t *testing.T) {
	s := &DockerSandbox{
		image:          "nl2chart-python:3.12",
		memoryLimit:    "512m",
		cpuLimit:       2,
		pidsLimit:      64,
		scriptDir:      t.TempDir(),
		keepScripts:    20,
		maxOutputBytes: 1048576,
		dsn:            "user:pass@tcp(10.0.0.5:3306)/appdb?charset=utf8mb4",
	}
	runFolder := t.TempDir()
	absRunFolder := filepath.ToSlash(mustAbs(t, runFolder))
	containerName := newContainerName()
	got, err := s.buildRunArgs(containerName, runFolder)
	if err != nil {
		t.Fatalf("buildRunArgs: %v", err)
	}
	want := []string{
		"run",
		"--name", containerName,
		"--rm",
		"--read-only",
		"--tmpfs", "/tmp",
		"-v", absRunFolder + ":/workspace:ro",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "64",
		"--memory", "512m",
		"--cpus", "2",
		"--network", "none",
		"nl2chart-python:3.12",
		"/workspace/script.py",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildRunArgs = %#v\nwant %#v", got, want)
	}
}

// TestBuildRunArgsMinimal 验证未配置网络/内存/CPU/DSN 时参数的省略行为，
// 断网参数 --network none 始终存在；--rm 自动清理；挂载路径转为绝对+正斜杠。
func TestBuildRunArgsMinimal(t *testing.T) {
	s := &DockerSandbox{image: "img", pidsLimit: 64}
	runFolder := t.TempDir()
	absRunFolder := filepath.ToSlash(mustAbs(t, runFolder))
	got, err := s.buildRunArgs("nl2chart_test", runFolder)
	if err != nil {
		t.Fatalf("buildRunArgs: %v", err)
	}
	want := []string{
		"run",
		"--name", "nl2chart_test",
		"--rm",
		"--read-only",
		"--tmpfs", "/tmp",
		"-v", absRunFolder + ":/workspace:ro",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "64",
		"--network", "none",
		"img",
		"/workspace/script.py",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildRunArgs = %#v\nwant %#v", got, want)
	}
}

// mustAbs 返回 p 的绝对路径；失败时终止测试，帮助拼接预期挂载参数。
func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatalf("mustAbs: %v", err)
	}
	return abs
}

// TestBuildRunArgsNoDBCreds 验证无论 dsn 是否配置，buildRunArgs 输出
// 均不再包含 DB_PASSWORD/DB_DSN 环境变量；非法 DSN 也不再导致参数组装失败。
func TestBuildRunArgsNoDBCreds(t *testing.T) {
	s := &DockerSandbox{image: "img", pidsLimit: 64, dsn: "://bad"}
	args, err := s.buildRunArgs("nl2chart_test", t.TempDir())
	if err != nil {
		t.Fatalf("buildRunArgs should not fail on invalid dsn: %v", err)
	}
	for _, a := range args {
		if strings.HasPrefix(a, "DB_PASSWORD=") || strings.HasPrefix(a, "DB_DSN=") {
			t.Errorf("buildRunArgs should not inject DB creds, got %q in args", a)
		}
	}
}

// TestExecuteInjectsDataFile 验证 data 非空时，执行序列会把运行目录只读挂载到
// /workspace，且不产生 docker cp 命令；运行目录中包含 script.py 与
// input_data.json。通过替换 execCommandContext mock docker 命令序列，避免依赖
// 真实 Docker。
func TestExecuteInjectsDataFile(t *testing.T) {
	var recorded [][]string
	oldExec := execCommandContext
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		recorded = append(recorded, append([]string{name}, args...))
		// docker run 输出非 JSON，使 Execute 返回解析错误；其余命令直接成功。
		if name == "docker" && len(args) >= 1 && args[0] == "run" {
			return exec.CommandContext(ctx, "go", "env", "GOOS")
		}
		return exec.CommandContext(ctx, "go", "version")
	}
	defer func() { execCommandContext = oldExec }()

	dir := t.TempDir()
	s := &DockerSandbox{
		image:          "img",
		pidsLimit:      64,
		scriptDir:      dir,
		keepScripts:    5,
		timeout:        5 * time.Second,
		maxOutputBytes: 1024,
	}
	script := "print(1)"
	data := []byte(`{"queries":[]}`)
	_, err := s.Execute(context.Background(), script, data)
	if err == nil {
		t.Fatal("Execute with mock should fail due to invalid stdout")
	}

	var runFolder string
	for _, cmd := range recorded {
		if len(cmd) < 7 || cmd[0] != "docker" || cmd[1] != "run" {
			continue
		}
		for i := 0; i < len(cmd)-1; i++ {
			if cmd[i] == "-v" {
				if strings.HasSuffix(cmd[i+1], ":/workspace:ro") {
					runFolder = strings.TrimSuffix(cmd[i+1], ":/workspace:ro")
				}
			}
		}
	}
	if runFolder == "" {
		t.Fatalf("expected docker run to mount run folder to /workspace:ro, recorded: %v", recorded)
	}

	for _, cmd := range recorded {
		if len(cmd) >= 2 && cmd[0] == "docker" && cmd[1] == "cp" {
			t.Errorf("mount mode should not use docker cp, got: %v", cmd)
		}
	}

	scriptBytes, err := os.ReadFile(filepath.Join(runFolder, "script.py"))
	if err != nil {
		t.Fatalf("read script.py in run folder: %v", err)
	}
	if string(scriptBytes) != script {
		t.Errorf("script.py content = %q, want %q", scriptBytes, script)
	}
	dataBytes, err := os.ReadFile(filepath.Join(runFolder, "input_data.json"))
	if err != nil {
		t.Fatalf("read input_data.json in run folder: %v", err)
	}
	if string(dataBytes) != string(data) {
		t.Errorf("input_data.json content = %q, want %q", dataBytes, data)
	}
}

// TestExecuteSkipsEmptyDataFile 验证 data 为空或 nil 时运行目录中不存在
// input_data.json，且不产生 docker cp 命令。
func TestExecuteSkipsEmptyDataFile(t *testing.T) {
	var recorded [][]string
	var runFolders []string
	oldExec := execCommandContext
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		recorded = append(recorded, append([]string{name}, args...))
		if name == "docker" && len(args) >= 1 && args[0] == "run" {
			return exec.CommandContext(ctx, "go", "env", "GOOS")
		}
		return exec.CommandContext(ctx, "go", "version")
	}
	defer func() { execCommandContext = oldExec }()

	s := &DockerSandbox{
		image:          "img",
		pidsLimit:      64,
		scriptDir:      t.TempDir(),
		keepScripts:    5,
		timeout:        5 * time.Second,
		maxOutputBytes: 1024,
	}
	for _, data := range [][]byte{nil, {}} {
		recorded = nil
		_, err := s.Execute(context.Background(), "print(1)", data)
		if err == nil {
			t.Fatal("Execute with mock should fail due to invalid stdout")
		}
		for _, cmd := range recorded {
			if len(cmd) >= 2 && cmd[0] == "docker" && cmd[1] == "cp" {
				t.Errorf("mount mode should not use docker cp, got: %v", cmd)
			}
		}
		var runFolder string
		for _, cmd := range recorded {
			if len(cmd) < 7 || cmd[0] != "docker" || cmd[1] != "run" {
				continue
			}
			for i := 0; i < len(cmd)-1; i++ {
				if cmd[i] == "-v" && strings.HasSuffix(cmd[i+1], ":/workspace:ro") {
					runFolder = strings.TrimSuffix(cmd[i+1], ":/workspace:ro")
				}
			}
		}
		if runFolder == "" {
			t.Fatalf("expected docker run to mount run folder to /workspace:ro, recorded: %v", recorded)
		}
		if _, err := os.Stat(filepath.Join(runFolder, "input_data.json")); !os.IsNotExist(err) {
			t.Errorf("empty data should not create input_data.json in run folder %s", runFolder)
		}
		runFolders = append(runFolders, runFolder)
	}
	_ = runFolders
}

// TestContainerNameUniqueness 验证 newContainerName 生成的容器名带 nl2chart_ 前缀
// 且每次调用唯一，保证并发执行时 docker run --name 不冲突、docker stop 精确命中。
func TestContainerNameUniqueness(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		name := newContainerName()
		if !strings.HasPrefix(name, "nl2chart_") {
			t.Fatalf("container name %q should start with nl2chart_", name)
		}
		if seen[name] {
			t.Fatalf("container name %q duplicated across calls", name)
		}
		seen[name] = true
	}
}

// TestPrepareRunFolder 验证运行目录创建：目录名符合 run_<unixnano>_<rand>
// 格式，内含 script.py，data 非空时包含 input_data.json。
func TestPrepareRunFolder(t *testing.T) {
	s := &DockerSandbox{scriptDir: t.TempDir()}
	content := "print(1)\n"
	data := []byte(`{"queries":[]}`)
	folder, scriptPath, err := s.prepareRunFolder(content, data)
	if err != nil {
		t.Fatalf("prepareRunFolder: %v", err)
	}
	base := filepath.Base(folder)
	if !strings.HasPrefix(base, "run_") {
		t.Errorf("run folder name %q should match run_<...> pattern", base)
	}
	if filepath.Dir(folder) != s.scriptDir {
		t.Errorf("run folder created at %q, want dir %q", filepath.Dir(folder), s.scriptDir)
	}
	if filepath.Base(scriptPath) != "script.py" {
		t.Errorf("script filename %q want script.py", filepath.Base(scriptPath))
	}
	if scriptPath != filepath.Join(folder, "script.py") {
		t.Errorf("script path %q not inside run folder %q", scriptPath, folder)
	}
	b, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read script file: %v", err)
	}
	if string(b) != content {
		t.Errorf("script content = %q, want %q", string(b), content)
	}
	dataBytes, err := os.ReadFile(filepath.Join(folder, "input_data.json"))
	if err != nil {
		t.Fatalf("read input_data.json: %v", err)
	}
	if string(dataBytes) != string(data) {
		t.Errorf("input_data.json content = %q, want %q", dataBytes, data)
	}

	// 空数据不应写入 input_data.json。
	folder2, _, err := s.prepareRunFolder(content, nil)
	if err != nil {
		t.Fatalf("prepareRunFolder(empty data): %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder2, "input_data.json")); !os.IsNotExist(err) {
		t.Errorf("empty data should not create input_data.json in run folder %s", folder2)
	}
}

// TestPruneScripts 验证留痕运行目录共享保留策略：按修改时间保留最近 keep 个，
// 超限删除最旧的，无关文件不受影响。
func TestPruneScripts(t *testing.T) {
	base := time.Now().Add(-24 * time.Hour)
	const newest = 5
	root := t.TempDir()
	for i := 0; i < newest; i++ {
		name := filepath.Join(root, fmt.Sprintf("run_%d_script", 100+i))
		if err := os.MkdirAll(name, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(name, "script.py"), []byte("print(1)"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, base, base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < newest; i++ {
		name := filepath.Join(root, fmt.Sprintf("run_%d_data", 200+i))
		if err := os.MkdirAll(name, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(name, "input_data.json"), []byte(`{"queries":[]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		// 数据目录整体比脚本目录更新，确保混合时按时间排序保留最新的。
		if err := os.Chtimes(name, base, base.Add(time.Duration(i+newest)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	keepMe := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(keepMe, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := pruneScripts(root, 2); err != nil {
		t.Fatalf("pruneScripts: %v", err)
	}

	// 最新 2 个目录是 run_203_data/run_204_data，其余运行目录均应删除。
	remaining := map[string]bool{}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		remaining[e.Name()] = true
	}
	for _, keep := range []string{"run_203_data", "run_204_data", "notes.txt"} {
		if !remaining[keep] {
			t.Errorf("expected %q to be kept after prune", keep)
		}
	}
	for _, drop := range []string{"run_100_script", "run_104_script", "run_202_data"} {
		if remaining[drop] {
			t.Errorf("expected %q to be pruned", drop)
		}
	}

	// keep 不小于目录数时全部保留。
	if err := pruneScripts(root, 10); err != nil {
		t.Fatalf("pruneScripts(keep=10): %v", err)
	}
	entries, _ = os.ReadDir(root)
	if len(entries) != 3 {
		t.Errorf("after pruneScripts(keep=10) should keep all 3 entries, got %d", len(entries))
	}

	// keep=0 时清空全部留痕运行目录，无关文件保留。
	if err := pruneScripts(root, 0); err != nil {
		t.Fatalf("pruneScripts(keep=0): %v", err)
	}
	entries, _ = os.ReadDir(root)
	if len(entries) != 1 || entries[0].Name() != "notes.txt" {
		t.Errorf("after pruneScripts(keep=0) only notes.txt should remain, got %v", entries)
	}
}

// TestPruneScriptsNegativeKeep 验证负保留数报错。
func TestPruneScriptsNegativeKeep(t *testing.T) {
	if err := pruneScripts(t.TempDir(), -1); err == nil {
		t.Fatal("pruneScripts with negative keep should fail, got nil error")
	}
}

// TestCappedBuffer 验证输出限长捕获：超出 limit 的字节被丢弃并标记截断，
// 输入仍被完整消费（Write 返回 len(p), nil）。
func TestCappedBuffer(t *testing.T) {
	var w cappedBuffer
	w.limit = 5
	n, err := w.Write([]byte("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("Write returned (%d, %v), want (6, nil)", n, err)
	}
	if got := string(w.Bytes()); got != "abcde" {
		t.Errorf("Bytes = %q, want %q", got, "abcde")
	}
	if !w.truncated {
		t.Error("truncated should be true when output exceeds limit")
	}

	// limit<=0 表示不设上限。
	var w2 cappedBuffer
	w2.Write([]byte("hello world"))
	if w2.truncated || string(w2.Bytes()) != "hello world" {
		t.Errorf("unlimited buffer should keep all bytes, got %q truncated=%v", w2.Bytes(), w2.truncated)
	}
}

// TestNewDockerSandbox 验证构造函数默认值兜底。
func TestNewDockerSandbox(t *testing.T) {
	s := NewDockerSandbox(&config.SandboxConfig{}, &config.DatasourceConfig{DSN: "user:pass@tcp(h:3306)/d"})
	if s.image != DefaultDockerImage {
		t.Errorf("image = %q, want default %q", s.image, DefaultDockerImage)
	}
	if s.pidsLimit != config.DefaultSandboxPidsLimit {
		t.Errorf("pidsLimit = %d, want %d", s.pidsLimit, config.DefaultSandboxPidsLimit)
	}
	if s.maxOutputBytes != config.DefaultMaxOutputBytes {
		t.Errorf("maxOutputBytes = %d, want %d", s.maxOutputBytes, config.DefaultMaxOutputBytes)
	}
	if s.keepScripts != config.DefaultSandboxKeepScripts {
		t.Errorf("keepScripts = %d, want %d", s.keepScripts, config.DefaultSandboxKeepScripts)
	}
	if s.dsn != "user:pass@tcp(h:3306)/d" {
		t.Errorf("dsn = %q, want injected value", s.dsn)
	}
	if s.scriptDir != config.DefaultScriptDir {
		t.Errorf("scriptDir = %q, want default %q", s.scriptDir, config.DefaultScriptDir)
	}
}

// TestNewDockerSandboxSandboxDSN 验证 SandboxDSN 优先于 DSN：配置了 sandbox_dsn
// 时沙箱应使用 sandbox_dsn 的值，未配置时回退到主 DSN。
func TestNewDockerSandboxSandboxDSN(t *testing.T) {
	// 配置了 sandbox_dsn → 使用 sandbox_dsn
	s := NewDockerSandbox(&config.SandboxConfig{}, &config.DatasourceConfig{
		DSN:        "user:pass@tcp(mysql:3306)/db",
		SandboxDSN: "user:pass@tcp(host.docker.internal:3306)/db",
	})
	if s.dsn != "user:pass@tcp(host.docker.internal:3306)/db" {
		t.Errorf("dsn = %q, want sandbox_dsn value", s.dsn)
	}

	// 未配置 sandbox_dsn → 回退到主 DSN
	s2 := NewDockerSandbox(&config.SandboxConfig{}, &config.DatasourceConfig{
		DSN: "user:pass@tcp(mysql:3306)/db",
	})
	if s2.dsn != "user:pass@tcp(mysql:3306)/db" {
		t.Errorf("dsn = %q, want main dsn fallback value", s2.dsn)
	}
}

// TestNewDockerSandboxTimeout 验证 timeout 字段的读取与缺省兜底：
// 显式配置的 cfg.Timeout（config.Duration）转换为 time.Duration 赋给字段；
// 缺省时等于 config.DefaultSandboxTimeout。
func TestNewDockerSandboxTimeout(t *testing.T) {
	s := NewDockerSandbox(&config.SandboxConfig{Timeout: config.Duration(30 * time.Second)}, nil)
	if s.timeout != 30*time.Second {
		t.Errorf("timeout = %v, want 30s", s.timeout)
	}
	s2 := NewDockerSandbox(&config.SandboxConfig{}, nil)
	if s2.timeout != config.DefaultSandboxTimeout {
		t.Errorf("timeout = %v, want default %v", s2.timeout, config.DefaultSandboxTimeout)
	}
}

// TestExecuteWithDocker 是本机装有 Docker 时的真实冒烟测试：执行输出结果 JSON 的
// 最小脚本，验证 QueryResult 归一化。无 Docker 或镜像未构建时自动跳过。
func TestExecuteWithDocker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not found, skipping real docker smoke test")
	}
	s := NewDockerSandbox(&config.SandboxConfig{
		MemoryLimit: "256m",
		CPULimit:    1,
	}, nil)
	s.scriptDir = t.TempDir()
	s.keepScripts = 5

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	script := "import json\n" +
		"print(json.dumps({'columns': ['x', 'y'], 'rows': [[1, 2.5], [3, 4.5]]}))\n"
	res, err := s.Execute(ctx, script, nil)
	if err != nil {
		t.Skipf("docker smoke skipped (image missing or docker daemon unavailable): %v", err)
	}
	if len(res.Columns) != 2 || len(res.Rows) != 2 {
		t.Fatalf("unexpected smoke result: %+v", res)
	}
	if res.Types[0] != datasource.ColumnTypeNumber || res.Types[1] != datasource.ColumnTypeNumber {
		t.Errorf("smoke types = %v, want [number number]", res.Types)
	}
	// 冒烟执行后应留下留痕脚本（位于 run_<...> 目录内），且保留策略生效。
	if s.LastScriptPath() == "" {
		t.Error("LastScriptPath should record the script file after execution")
	}
	if !strings.Contains(filepath.Base(filepath.Dir(s.LastScriptPath())), "run_") {
		t.Errorf("LastScriptPath should be inside a run folder, got %q", s.LastScriptPath())
	}
}

// TestExecuteTimeoutWithDocker 验证超时路径：脚本 sleep 30 秒，执行 ctx 用 2 秒
// 短超时，应返回含超时语义（deadline exceeded/timeout）且格式为 execute aborted 的
// 错误，同时容器会被唯一容器名 + docker stop 强杀清理。无 Docker 时自动跳过
// （skip 写法参考 TestExecuteWithDocker）。
func TestExecuteTimeoutWithDocker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not found, skipping timeout smoke test")
	}
	s := NewDockerSandbox(&config.SandboxConfig{
		MemoryLimit: "256m",
		CPULimit:    1,
	}, nil)
	s.scriptDir = t.TempDir()
	s.keepScripts = 5

	// 执行 ctx 短超时 2 秒，脚本 sleep 30 秒，必然触发超时强杀路径。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	script := "import time\n" +
		"time.sleep(30)\n" +
		"print(1)\n"
	_, err := s.Execute(ctx, script, nil)
	if err == nil {
		t.Fatal("Execute should fail on timeout, got nil error")
	}
	lower := strings.ToLower(err.Error())
	if !strings.Contains(lower, "deadline exceeded") && !strings.Contains(lower, "timeout") {
		t.Errorf("timeout error should mention deadline/timeout, got: %v", err)
	}
	if !strings.Contains(err.Error(), "execute aborted") {
		t.Errorf("timeout error should use 'execute aborted' format, got: %v", err)
	}
}

// TestBuildRunArgsAlwaysNoNetwork 验证断网参数始终生效：无论 network 字段
// 取值如何（空或 internal），buildRunArgs 均注入 --network none，
// 配置项已不再影响容器网络。
func TestBuildRunArgsAlwaysNoNetwork(t *testing.T) {
	for _, net := range []string{"", "internal", "none"} {
		s := &DockerSandbox{
			image:     "img",
			network:   net,
			pidsLimit: 64,
		}
		args, err := s.buildRunArgs("nl2chart_c", t.TempDir())
		if err != nil {
			t.Fatalf("buildRunArgs(network=%q): %v", net, err)
		}
		found := false
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--network" && args[i+1] == "none" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("network=%q: --network none pair missing in args: %v", net, args)
		}
		for _, a := range args {
			if a == "internal" {
				t.Errorf("network=%q: args must not contain internal, got %v", net, args)
			}
		}
	}
}

// TestExecuteEmptyScriptAndNilReceiver 验证空脚本与 nil receiver 均被显式拒绝。
func TestExecuteEmptyScriptAndNilReceiver(t *testing.T) {
	// 1. nil receiver：直接返回 "nil receiver" 错误。
	var s *DockerSandbox
	if _, err := s.Execute(context.Background(), "print(1)", nil); err == nil || !strings.Contains(err.Error(), "nil receiver") {
		t.Errorf("nil receiver Execute should error with nil receiver, got %v", err)
	}

	// 2. 非 nil 但脚本空字符串/全空格：返回 "script is empty" 错误。
	s2 := NewDockerSandbox(&config.SandboxConfig{}, nil)
	cases := []string{"", "   ", "\t\n\r"}
	for _, c := range cases {
		if _, err := s2.Execute(context.Background(), c, nil); err == nil || !strings.Contains(err.Error(), "script is empty") {
			t.Errorf("Execute(empty script %q) should error with script empty, got %v", c, err)
		}
	}
	// 空脚本路径不写入 lastScript。
	if s2.LastScriptPath() != "" {
		t.Errorf("lastScript should remain empty after rejected execute, got %q", s2.LastScriptPath())
	}
}

// TestCappedBufferBoundary 验证输出上限边界：恰好等于、超出一字节、分多次写累计超。
func TestCappedBufferBoundary(t *testing.T) {
	// A) 恰好等于 limit：不截断。
	var w cappedBuffer
	w.limit = 5
	n, err := w.Write([]byte("abcde"))
	if err != nil || n != 5 {
		t.Fatalf("Write returned (%d, %v)", n, err)
	}
	if string(w.Bytes()) != "abcde" || w.truncated {
		t.Errorf("at exact limit bytes=%q truncated=%v, want abcde false", string(w.Bytes()), w.truncated)
	}

	// B) 再写 1 字节 → 截断。
	n, err = w.Write([]byte("X"))
	if err != nil || n != 1 {
		t.Fatalf("Write returned (%d, %v)", n, err)
	}
	if !w.truncated || string(w.Bytes()) != "abcde" {
		t.Errorf("after overflow bytes=%q truncated=%v", string(w.Bytes()), w.truncated)
	}

	// C) 分多次写累计超限：每次都返回 len(p)。
	var w2 cappedBuffer
	w2.limit = 3
	for _, s := range []string{"1", "2", "3", "4", "5"} {
		n, err = w2.Write([]byte(s))
		if err != nil || n != len(s) {
			t.Fatalf("partial write returned (%d, %v) for %q", n, err, s)
		}
	}
	if !w2.truncated || string(w2.Bytes()) != "123" {
		t.Errorf("cumulative write: bytes=%q truncated=%v, want 123 true", string(w2.Bytes()), w2.truncated)
	}
}

// TestParseSandboxOutputMixedTypesFallbackString 验证：
//  - 列中出现 null 与其他类型混合 → 类型集合长度 > 1 时退化为 string
//  - types 字段缺省时每列类型正确推断
func TestParseSandboxOutputMixedTypesFallbackString(t *testing.T) {
	out := `{"columns":["mixed","all_null","string_nulls"],"rows":[["hello",null,null],[123,null,"2026-08-11 12:00:00"],[true,null,"x"]]}`
	res, err := parseSandboxOutput([]byte(out))
	if err != nil {
		t.Fatalf("parseSandboxOutput: %v", err)
	}
	// mixed 列出现 string/number/boolean 三种 → 推断为 string
	if res.Types[0] != datasource.ColumnTypeString {
		t.Errorf("mixed column type = %q, want string fallback", res.Types[0])
	}
	// all_null 列类型集合为空 → 推断为 string（空集合长度 0 非 1）
	if res.Types[1] != datasource.ColumnTypeString {
		t.Errorf("all_null column type = %q, want string fallback", res.Types[1])
	}
	// string_nulls 列有 time 字符串 + 普通字符串 + null → 混合推断 string
	if res.Types[2] != datasource.ColumnTypeString {
		t.Errorf("string_nulls column type = %q, want string fallback", res.Types[2])
	}
	if res.TotalCount != 3 {
		t.Errorf("TotalCount = %d, want 3", res.TotalCount)
	}
}

// TestStderrSummaryBoundary 验证 stderr 摘要边界：空、恰好上限、超上限截断。
func TestStderrSummaryBoundary(t *testing.T) {
	// 空 → (no stderr)
	if s := stderrSummary(nil); s != "(no stderr)" {
		t.Errorf("empty stderr summary = %q", s)
	}
	if s := stderrSummary([]byte("   \n\t  ")); s != "(no stderr)" {
		t.Errorf("whitespace stderr summary = %q", s)
	}

	// 短内容原样返回。
	if s := stderrSummary([]byte("boom")); s != "boom" {
		t.Errorf("short stderr summary = %q, want boom", s)
	}

	// 超过上限则截断并附带提示。
	big := make([]byte, maxStderrBytes+10)
	for i := range big {
		big[i] = 'x'
	}
	s := stderrSummary(big)
	if !strings.HasSuffix(s, "...(truncated)") {
		t.Errorf("oversized stderr should end with ...(truncated), got len=%d suffix=%q", len(s), s[max(0, len(s)-20):])
	}
}

// TestLastScriptPathNilReceiverSafety 验证 LastScriptPath 对 nil receiver 安全。
func TestLastScriptPathNilReceiverSafety(t *testing.T) {
	var s *DockerSandbox
	if got := s.LastScriptPath(); got != "" {
		t.Errorf("nil LastScriptPath = %q, want empty", got)
	}
}
