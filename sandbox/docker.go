package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/logging"
)

// execCommandContext 是 exec.CommandContext 的可替换包装，便于单测 mock
// docker 命令序列而不依赖真实 Docker 环境。
var execCommandContext = exec.CommandContext

const (
	// DefaultDockerImage 沙箱执行默认使用的 Docker 镜像。
	DefaultDockerImage = "nl2chart-python:3.12"
	// containerScriptPath 脚本在容器内的目标路径（/workspace 下，运行目录只读挂载）。
	containerScriptPath = "/workspace/script.py"
	// maxStderrBytes stderr 内容捕获进错误信息时的最大保留长度。
	maxStderrBytes = 64 * 1024
)

// DockerSandbox 基于 Docker 的沙箱执行器：每次执行在宿主保留目录下创建独立
// 运行目录 run_<unixnano>_<rand>，内含 script.py 与可选的 input_data.json；
// 通过 docker create（将运行目录只读挂载到 /workspace）→ docker start -a 把脚本
// 送入容器执行，stdout 结果 JSON 归一化为 QueryResult。
type DockerSandbox struct {
	// image 沙箱使用的 Docker 镜像。
	image string
	// memoryLimit 容器内存上限（如 "512m"），空表示不限制。
	memoryLimit string
	// cpuLimit 容器 CPU 配额（核数），0 表示不限制。
	cpuLimit int
	// pidsLimit 容器 PID 数量上限。
	pidsLimit int
	// timeout 沙箱执行超时时间，0 时由构造函数兜底为 config.DefaultSandboxTimeout。
	timeout time.Duration
	// maxOutputBytes stdout 读取上限，超出则截断报错。
	maxOutputBytes int
	// scriptDir 宿主留痕运行目录保留目录，默认 os.TempDir()，可通过字段配置。
	scriptDir string
	// keepScripts 宿主留痕运行目录保留最近次数，超限自动清理最旧的。
	keepScripts int
	// lastScript 最近一次执行写入的宿主脚本绝对路径（位于运行目录内，审计用，
	// 供 State.ScriptFile 读取）。
	lastScript string
}

// NewDockerSandbox 根据配置创建 Docker 沙箱执行器。缺省字段回退到默认值，
// 其中脚本保留目录默认为 ./scripts（当前工作目录下的 scripts 子目录）。
// 沙箱仅做纯数据分析，不向容器注入任何数据库凭据。
func NewDockerSandbox(cfg *config.SandboxConfig) *DockerSandbox {
	s := &DockerSandbox{}
	if cfg != nil {
		s.image = cfg.DockerImage
		s.memoryLimit = cfg.MemoryLimit
		s.cpuLimit = cfg.CPULimit
		s.pidsLimit = cfg.PidsLimit
		s.timeout = time.Duration(cfg.Timeout)
		s.maxOutputBytes = cfg.MaxOutputBytes
		s.keepScripts = cfg.KeepScripts
		s.scriptDir = cfg.ScriptDir
	}
	// 默认值兜底。
	if s.image == "" {
		s.image = DefaultDockerImage
	}
	if s.pidsLimit <= 0 {
		s.pidsLimit = config.DefaultSandboxPidsLimit
	}
	if s.timeout <= 0 {
		s.timeout = config.DefaultSandboxTimeout
	}
	if s.maxOutputBytes <= 0 {
		s.maxOutputBytes = config.DefaultMaxOutputBytes
	}
	if s.keepScripts <= 0 {
		s.keepScripts = config.DefaultSandboxKeepScripts
	}
	if s.scriptDir == "" {
		s.scriptDir = config.DefaultScriptDir
	}
	return s
}

// Execute 在 Docker 沙箱中执行 Python 脚本并将 stdout 归一化为 QueryResult。
// 当 data 非空时，将其写入运行目录中的 input_data.json，随脚本一起只读挂载到
// /workspace，供脚本读取；空数据跳过写入。
// 执行流程：prepareRunFolder → docker run（-v runFolder:/workspace:ro --rm），
// 容器退出后自动删除。
func (s *DockerSandbox) Execute(ctx context.Context, script string, data []byte) (*datasource.QueryResult, error) {
	if s == nil {
		return nil, errors.New("docker sandbox: nil receiver")
	}
	if strings.TrimSpace(script) == "" {
		return nil, errors.New("docker sandbox: script is empty")
	}

	// 1. 创建本次执行的运行目录，写入 script.py 与可选 input_data.json。
	runFolder, scriptPath, err := s.prepareRunFolder(script, data)
	if err != nil {
		return nil, err
	}
	s.lastScript = scriptPath

	// 2. 组装 docker run 参数（含 --rm 自动清理、运行目录只读挂载与容器加固选项）。
	containerName := newContainerName()
	runArgs, err := s.buildRunArgs(containerName, runFolder)
	if err != nil {
		return nil, err
	}

	// 3. docker run：创建并启动容器，--rm 保证退出后自动删除。
	// 用 sandbox.timeout 包装执行上下文：超时后 exec.CommandContext 自动
	// kill docker CLI 进程（容器本身可能仍在运行，需 docker stop 强杀）。
	execCtx, execCancel := context.WithTimeout(ctx, s.timeout)
	defer execCancel()

	slog.InfoContext(ctx, "docker run",
		slog.String("category", logging.CategorySession),
		slog.String("cmd", "docker "+strings.Join(maskSensitiveArgs(runArgs), " ")),
		slog.String("container", containerName),
	)

	var stdout cappedBuffer
	stdout.limit = s.maxOutputBytes
	var stderr cappedBuffer
	stderr.limit = maxStderrBytes
	runCmd := execCommandContext(execCtx, "docker", runArgs...)
	runCmd.Stdout = &stdout
	runCmd.Stderr = &stderr
	runErr := runCmd.Run()

	// 4. 执行结束后按保留策略清理超限的最旧运行目录（留痕目录本身不删除）。
	if err := pruneScripts(s.scriptDir, s.keepScripts); err != nil {
		// 清理失败不阻塞主流程，仅静默丢弃。
		_ = err
	}

	// 5. stdout 超限：结果已不完整，直接报错并截断。
	if stdout.truncated {
		return nil, fmt.Errorf("docker sandbox: stdout exceeds max_output_bytes (%d), output truncated", s.maxOutputBytes)
	}

	// 6. 执行失败：超时/取消优先展示执行上下文原因，其余为 docker 自身错误，
	// 均附带 stderr 摘要。超时/取消时容器可能仍在运行（--rm 仅在容器正常退出
	// 时自动删除），需以独立短超时 ctx 执行 docker stop 强杀容器兜底。
	if runErr != nil {
		if execCtxErr := execCtx.Err(); execCtxErr != nil {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
			slog.InfoContext(ctx, "docker stop",
				slog.String("category", logging.CategorySession),
				slog.String("cmd", "docker stop "+containerName),
			)
			_ = execCommandContext(stopCtx, "docker", "stop", containerName).Run()
			stopCancel()
			return nil, fmt.Errorf("docker sandbox: execute aborted: %w: %s", execCtxErr, stderrSummary(stderr.Bytes()))
		}
		return nil, fmt.Errorf("docker sandbox: docker run failed: %v: %s", runErr, stderrSummary(stderr.Bytes()))
	}

	// 7. stdout JSON 归一化为 QueryResult。
	result, err := parseSandboxOutput(stdout.Bytes())
	if err != nil {
		return nil, err
	}
	return result, nil
}

// LastScriptPath 返回最近一次执行写入的宿主脚本绝对路径（位于运行目录内），
// 供 State.ScriptFile 审计使用；尚未执行过时返回空字符串。
func (s *DockerSandbox) LastScriptPath() string {
	if s == nil {
		return ""
	}
	return s.lastScript
}

// prepareRunFolder 创建本次执行的宿主运行目录 run_<unixnano>_<rand>，写入
// script.py；data 非空时同时写入 input_data.json。返回运行目录绝对路径与脚本
// 文件绝对路径，便于后续挂载与审计。
func (s *DockerSandbox) prepareRunFolder(script string, data []byte) (folderPath, scriptPath string, err error) {
	dir := s.scriptDir
	if dir == "" {
		dir = config.DefaultScriptDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", fmt.Errorf("docker sandbox: create script dir: %w", err)
	}
	folderName := fmt.Sprintf("run_%d_%s", time.Now().UnixNano(), randomSuffix())
	folderPath = filepath.Join(dir, folderName)
	if err := os.MkdirAll(folderPath, 0o755); err != nil {
		return "", "", fmt.Errorf("docker sandbox: create run folder: %w", err)
	}
	scriptPath = filepath.Join(folderPath, "script.py")
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		return "", "", fmt.Errorf("docker sandbox: write script file: %w", err)
	}
	if len(data) > 0 {
		dataPath := filepath.Join(folderPath, "input_data.json")
		if err := os.WriteFile(dataPath, data, 0o644); err != nil {
			return "", "", fmt.Errorf("docker sandbox: write data file: %w", err)
		}
	}
	return folderPath, scriptPath, nil
}

// randomSuffix 生成 8 字节随机数的十六进制字符串；随机源异常时回退到纳秒时间戳，
// 保证文件名仍保持唯一。
func randomSuffix() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

// newContainerName 生成每次执行唯一的容器名，形如 nl2chart_<unixnano>_<rand>，
// 时间戳+随机后缀保证并发执行时 docker run --name 不冲突，
// 供 docker run --name 参数与超时后 docker stop 强杀容器使用。
func newContainerName() string {
	return fmt.Sprintf("nl2chart_%d_%s", time.Now().UnixNano(), randomSuffix())
}

// maskSensitiveArgs 对 docker 参数中可能出现的敏感环境变量值进行脱敏，
// 返回替换为 ****** 的副本，供日志记录使用。当前实现保留对 DB_PASSWORD/DB_DSN
// 的兼容脱敏，即使 create 参数已不再注入二者，仍可避免历史脚本或外部注入泄露。
func maskSensitiveArgs(args []string) []string {
	masked := make([]string, len(args))
	copy(masked, args)
	for i, a := range masked {
		if strings.HasPrefix(a, "DB_PASSWORD=") || strings.HasPrefix(a, "DB_DSN=") {
			key := a[:strings.IndexByte(a, '=')+1]
			masked[i] = key + "******"
		}
	}
	return masked
}

// buildRunArgs 组装 docker run 参数并返回（不实际启动 docker，便于单测）。
// runFolder 为本次执行的宿主运行目录，会被只读挂载到容器的 /workspace；容器为
// --read-only 只读，/tmp 挂载为 tmpfs，二者保证根文件系统不可写而 /tmp 可写。
// containerName 为本次执行唯一的容器名（供 --name、docker stop 复用）。
// 使用 --rm 让容器正常退出后自动删除，省去手动 docker rm。
func (s *DockerSandbox) buildRunArgs(containerName, runFolder string) ([]string, error) {
	absRunFolder, err := filepath.Abs(runFolder)
	if err != nil {
		return nil, fmt.Errorf("docker sandbox: resolve absolute run folder: %w", err)
	}
	// Docker on Windows 需要宿主侧路径使用正斜杠，避免被识别为命名卷。
	absRunFolder = filepath.ToSlash(absRunFolder)
	args := []string{
		"run",
		"--name", containerName,
		"--rm",
		"--read-only",
		"--tmpfs", "/tmp",
		"-v", absRunFolder + ":/workspace:ro",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", strconv.Itoa(s.pidsLimit),
	}
	if s.memoryLimit != "" {
		args = append(args, "--memory", s.memoryLimit)
	}
	if s.cpuLimit > 0 {
		args = append(args, "--cpus", strconv.Itoa(s.cpuLimit))
	}

	// 网络约束：沙箱仅做数据分析，强制断网（--network none），杜绝任何网络连接
	// （含标准库 socket/http 直连数据库端口）。
	args = append(args, "--network", "none")

	// 镜像与入口命令参数：镜像 ENTRYPOINT 为 ["python","-B"]，脚本路径作为参数。
	args = append(args, s.image, containerScriptPath)
	return args, nil
}

// pruneScripts 按保留策略清理脚本保留目录中的留痕运行目录：仅保留最近
// keep 个 run_<...> 目录（按修改时间从新到旧），超出部分删除最旧的；目录中
// 无关条目（非 run_ 前缀的目录或文件）不受影响。keep 为 0 时清空全部运行目录。
// 返回清理过程中遇到的第一个错误。
func pruneScripts(dir string, keep int) error {
	if keep < 0 {
		return fmt.Errorf("prune scripts: keep must not be negative, got %d", keep)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("prune scripts: read dir: %w", err)
	}

	type runFolder struct {
		path    string
		modTime time.Time
	}
	var runs []runFolder
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if !isRunFolder(name) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			// 单个目录状态读取失败不阻塞整体清理。
			continue
		}
		runs = append(runs, runFolder{path: filepath.Join(dir, name), modTime: info.ModTime()})
	}
	if len(runs) <= keep {
		return nil
	}

	// 按修改时间升序（最旧在前）；同时间戳按文件名升序，保证清理结果确定。
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].modTime.Equal(runs[j].modTime) {
			return runs[i].path < runs[j].path
		}
		return runs[i].modTime.Before(runs[j].modTime)
	})
	var firstErr error
	for _, f := range runs[:len(runs)-keep] {
		if err := os.RemoveAll(f.path); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("prune scripts: remove %s: %w", f.path, err)
		}
	}
	return firstErr
}

// isRunFolder 判断目录名是否为沙箱留痕运行目录。
func isRunFolder(name string) bool {
	return strings.HasPrefix(name, "run_")
}

// cappedBuffer 是对 bytes.Buffer 的封装：最多保留 limit 字节（limit<=0 表示不设上限），
// 超出部分丢弃并置 truncated=true，同时继续消费输入避免管道写满阻塞进程。
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

// Write 实现 io.Writer。始终返回 len(p) 与 nil，保证 exec 复制 goroutine 不被中断。
func (w *cappedBuffer) Write(p []byte) (int, error) {
	if w.limit <= 0 {
		w.buf.Write(p)
		return len(p), nil
	}
	if remain := w.limit - w.buf.Len(); remain > 0 {
		if len(p) > remain {
			w.buf.Write(p[:remain])
			w.truncated = true
		} else {
			w.buf.Write(p)
		}
	} else {
		w.truncated = true
	}
	return len(p), nil
}

// Bytes 返回已捕获的内容。
func (w *cappedBuffer) Bytes() []byte {
	return w.buf.Bytes()
}

// stderrSummary 截取 stderr 内容并去除首尾空白，供错误信息引用；
// 空内容时返回 "(no stderr)"。
func stderrSummary(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > maxStderrBytes {
		s = s[:maxStderrBytes] + "...(truncated)"
	}
	if s == "" {
		return "(no stderr)"
	}
	return s
}

// sandboxOutputJSON 对应脚本 stdout 的结果 JSON 契约：{"columns","rows","types"?}。
type sandboxOutputJSON struct {
	Columns []string            `json:"columns"`
	Rows    [][]json.RawMessage `json:"rows"`
	Types   []string            `json:"types"`
}

// parseSandboxOutput 将脚本 stdout 的结果 JSON 归一化为 QueryResult：
// columns/rows 为必填字段；types 缺省时按每列取值推断 number/string/boolean/time。
// 输出非法（JSON 解析失败、字段缺失、行列宽度不一致、类型未知等）时返回错误。
func parseSandboxOutput(out []byte) (*datasource.QueryResult, error) {
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, errors.New("docker sandbox: script stdout is empty")
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var raw sandboxOutputJSON
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("docker sandbox: parse stdout JSON: %w", err)
	}

	// 必填字段校验。
	if len(raw.Columns) == 0 {
		return nil, errors.New("docker sandbox: stdout JSON missing columns")
	}
	if raw.Rows == nil {
		return nil, errors.New("docker sandbox: stdout JSON missing rows")
	}

	// 逐行解析并统计每列出现过的值类型。
	rows := make([][]any, 0, len(raw.Rows))
	colTypeSet := make([]map[datasource.ColumnType]bool, len(raw.Columns))
	for i := range raw.Columns {
		colTypeSet[i] = map[datasource.ColumnType]bool{}
	}
	for rIdx, rawRow := range raw.Rows {
		if len(rawRow) != len(raw.Columns) {
			return nil, fmt.Errorf("docker sandbox: row %d length %d mismatch columns %d",
				rIdx, len(rawRow), len(raw.Columns))
		}
		row := make([]any, len(rawRow))
		for cIdx, cell := range rawRow {
			v, t, err := parseSandboxValue(cell)
			if err != nil {
				return nil, fmt.Errorf("docker sandbox: row %d column %d: %w", rIdx, cIdx, err)
			}
			row[cIdx] = v
			if t != "" {
				colTypeSet[cIdx][t] = true
			}
		}
		rows = append(rows, row)
	}

	colTypes := make([]datasource.ColumnType, len(raw.Columns))
	if len(raw.Types) == 0 {
		// types 缺省：按值推断每列类型。
		for i := range colTypeSet {
			colTypes[i] = inferColumnType(colTypeSet[i])
		}
	} else {
		// types 显式给出：校验数量与取值合法性。
		if len(raw.Types) != len(raw.Columns) {
			return nil, fmt.Errorf("docker sandbox: types length %d mismatch columns %d",
				len(raw.Types), len(raw.Columns))
		}
		for i, t := range raw.Types {
			ct := datasource.ColumnType(strings.ToLower(strings.TrimSpace(t)))
			if !isKnownColumnType(ct) {
				return nil, fmt.Errorf("docker sandbox: unknown type %q for column %q", t, raw.Columns[i])
			}
			colTypes[i] = ct
		}
	}

	return &datasource.QueryResult{
		Columns:    raw.Columns,
		Rows:       rows,
		Types:      colTypes,
		TotalCount: int64(len(rows)),
	}, nil
}

// parseSandboxValue 解析单个 JSON 单元格为 Go 值并推断其类型：
// 数字区分 int64/float64（经 json.Number 判断），字符串按时间格式识别 time。
// 返回的类型为空字符串表示该格为空值（null）。
func parseSandboxValue(raw json.RawMessage) (any, datasource.ColumnType, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, "", errors.New("empty cell")
	}
	switch raw[0] {
	case 'n': // null
		return nil, "", nil
	case 't', 'f': // true / false
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, "", err
		}
		return v, datasource.ColumnTypeBoolean, nil
	case '"': // 字符串
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, "", err
		}
		if looksLikeTime(v) {
			return v, datasource.ColumnTypeTime, nil
		}
		return v, datasource.ColumnTypeString, nil
	default: // 数字（含整数、小数、指数、负数）
		var v json.Number
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, "", fmt.Errorf("invalid value %s", raw)
		}
		if n, err := v.Int64(); err == nil {
			return n, datasource.ColumnTypeNumber, nil
		}
		f, err := v.Float64()
		if err != nil {
			return nil, "", fmt.Errorf("invalid number %q", v)
		}
		return f, datasource.ColumnTypeNumber, nil
	}
}

// inferColumnType 根据一列中出现过的取值类型集合推断列类型：仅一种则取该类型，
// 全为空值或混合类型时退化为字符串。
func inferColumnType(set map[datasource.ColumnType]bool) datasource.ColumnType {
	if len(set) == 1 {
		for t := range set {
			return t
		}
	}
	return datasource.ColumnTypeString
}

// isKnownColumnType 判断类型是否为沙箱输出契约允许的四种分类之一。
func isKnownColumnType(t datasource.ColumnType) bool {
	switch t {
	case datasource.ColumnTypeNumber, datasource.ColumnTypeString,
		datasource.ColumnTypeBoolean, datasource.ColumnTypeTime:
		return true
	}
	return false
}

// timePrefixRe 匹配 "yyyy-mm-dd hh:mm:ss" 格式的日期时间前缀（兼容 T 分隔符）。
var timePrefixRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2}`)

// looksLikeTime 判断字符串是否为可识别的时间：RFC3339 或 "yyyy-mm-dd hh:mm:ss" 前缀。
func looksLikeTime(s string) bool {
	if _, err := time.Parse(time.RFC3339, s); err == nil {
		return true
	}
	if _, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return true
	}
	return timePrefixRe.MatchString(s)
}
