package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// setSSEHeaders 设置 text/event-stream 响应头，禁用代理/浏览器缓冲。
func setSSEHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
}

// writeSSE 把单个 ChatEvent 以 SSE 格式写入：`data: {json}\n\n`。
// 客户端断开（写错误）时返回错误，由调用方中止事件流。
func writeSSE(w io.Writer, ev ChatEvent) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("sse: marshal event: %w", err)
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return err
	}
	return nil
}
