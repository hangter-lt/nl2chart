package pipeline

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"testing"

	"github.com/cloudwego/eino-ext/devops"
)

// freePort 通过临时监听获取一个空闲的 TCP 端口并立即释放，用于启动
// devops 调试服务，避免与其他测试或本机服务冲突。
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for free port: %v", err)
	}
	defer ln.Close()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

// TestDevopsRegistersCompiledGraph 验证 Eino Devops 接入真实生效：
// devops.Init 之后编译的 Graph 会被调试服务捕获，可通过其 HTTP API
// 查询到名为 nl2chart 的图（等价于 IDE 插件连接 127.0.0.1:52538 后
// 能在图列表中看到该图）。
func TestDevopsRegistersCompiledGraph(t *testing.T) {
	port := freePort(t)
	if err := devops.Init(context.Background(), devops.WithDevServerPort(port)); err != nil {
		t.Fatalf("devops.Init: %v", err)
	}

	// 编译 pipeline（内部触发 Graph Compile，注册到 devops 服务）
	cm := scriptedModel()
	ds := newSmokeDatasource()
	_ = buildSmokePipeline(t, cm, ds)

	// 通过调试服务 HTTP API 校验已注册的图
	resp, err := http.Get("http://127.0.0.1:" + port + "/eino/devops/debug/v1/graphs")
	if err != nil {
		t.Fatalf("GET /eino/devops/debug/v1/graphs: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /eino/devops/debug/v1/graphs status = %d, want 200", resp.StatusCode)
	}

	var body struct {
		Data struct {
			Graphs []struct {
				Name string `json:"name"`
			} `json:"graphs"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode graphs response: %v", err)
	}

	for _, g := range body.Data.Graphs {
		if g.Name == "nl2chart" {
			return
		}
	}
	t.Fatalf("expected graph %q registered in devops server, got %+v", "nl2chart", body.Data.Graphs)
}
