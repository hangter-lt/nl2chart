package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

// fakeRunner 是 Runner 接口的测试替身：Run 按 preset 回调预设事件序列。
type fakeRunner struct {
	// preset 每次 Run 按序回调的事件（不含 done，Run 结束后由 fake 补发）。
	preset []ChatEvent
	// runErr 非 nil 时在回调完 preset 后返回该错误。
	runErr error
	// lastContent 记录最后一次 Run 的 userContent。
	lastContent string
	// lastHistory 记录最后一次 Run 收到的历史消息。
	lastHistory []*schema.Message
	// calls 记录 Run 被调用的次数。
	calls int
}

// Run 实现 Runner 接口：回调 preset 事件序列，末尾补发 done 事件。
func (f *fakeRunner) Run(_ context.Context, history []*schema.Message, userContent string, onEvent func(ChatEvent) error) ([]*schema.Message, error) {
	f.calls++
	f.lastContent = userContent
	f.lastHistory = history
	for _, ev := range f.preset {
		if err := onEvent(ev); err != nil {
			return nil, err
		}
	}
	if err := onEvent(ChatEvent{Type: EventDone}); err != nil {
		return nil, err
	}
	if f.runErr != nil {
		// 与 AgentRunner 一致：出错时先回调 error 事件再返回错误
		if err := onEvent(ChatEvent{Type: EventError, Error: f.runErr.Error()}); err != nil {
			return nil, err
		}
	}
	// 返回一条 assistant 消息供 handler 持久化
	return []*schema.Message{{Role: schema.Assistant, Content: "fake reply"}}, f.runErr
}

// newTestServer 用临时 Store + fake Runner 构建 httptest 服务器。
func newTestServer(t *testing.T, runner Runner) *httptest.Server {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if runner == nil {
		runner = &fakeRunner{preset: []ChatEvent{{Type: EventText, Content: "hi"}}}
	}
	srv := httptest.NewServer(NewHandler(store, runner))
	t.Cleanup(srv.Close)
	return srv
}

// doRequest 发起一次 HTTP 请求并返回响应。
func doRequest(t *testing.T, method, url string, body string) *http.Response {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, url, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// createConversation 通过 API 创建会话并返回响应 JSON。
func createConversation(t *testing.T, srv *httptest.Server) conversationSummary {
	t.Helper()
	resp := doRequest(t, http.MethodPost, srv.URL+"/api/conversations", "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	var c conversationSummary
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if c.ID == "" || c.Title != defaultConversationTitle {
		t.Fatalf("create response = %+v, want non-empty id and default title", c)
	}
	return c
}

// TestCreateConversation 验证 POST /api/conversations 返回 201 与完整字段
func TestCreateConversation(t *testing.T) {
	srv := newTestServer(t, nil)
	resp := doRequest(t, http.MethodPost, srv.URL+"/api/conversations", "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	var c conversationSummary
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if c.ID == "" || c.Title == "" || c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
		t.Errorf("response fields incomplete: %+v", c)
	}
	if c.Preview != "" || c.MessageCount != 0 {
		t.Errorf("create response should not include preview/message_count: %+v", c)
	}
}

// TestListConversations 验证 GET /api/conversations 返回列表（含 preview/message_count）
func TestListConversations(t *testing.T) {
	srv := newTestServer(t, nil)
	c1 := createConversation(t, srv)

	// 通过 chat 接口给 c1 追加一条消息后，列表应带 preview 与 message_count
	chatURL := srv.URL + "/api/conversations/" + c1.ID + "/chat"
	resp := doRequest(t, http.MethodPost, chatURL, `{"content":"统计销售额"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d, want 200", resp.StatusCode)
	}
	io.Copy(io.Discard, resp.Body)

	// 再建一个会话验证倒序与派生字段
	c2 := createConversation(t, srv)

	listResp := doRequest(t, http.MethodGet, srv.URL+"/api/conversations", "")
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d, want 200", listResp.StatusCode)
	}
	var list []conversationSummary
	if err := json.NewDecoder(listResp.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list len = %d, want 2", len(list))
	}
	// 最新更新的会话在前
	if list[0].ID != c2.ID {
		t.Errorf("list[0] = %q, want %q", list[0].ID, c2.ID)
	}
	if list[1].ID != c1.ID {
		t.Errorf("list[1] = %q, want %q", list[1].ID, c1.ID)
	}
	if list[1].Preview != "统计销售额" || list[1].MessageCount != 2 {
		t.Errorf("list[1] preview/message_count = (%q, %d), want (统计销售额, 2)",
			list[1].Preview, list[1].MessageCount)
	}
}

// TestGetMessages 验证 GET /api/conversations/{id}/messages 返回消息列表
func TestGetMessages(t *testing.T) {
	srv := newTestServer(t, nil)
	c := createConversation(t, srv)

	// 通过 chat 接口追加 user/assistant 消息
	resp := doRequest(t, http.MethodPost, srv.URL+"/api/conversations/"+c.ID+"/chat", `{"content":"你好"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d, want 200", resp.StatusCode)
	}
	io.Copy(io.Discard, resp.Body)

	msgsResp := doRequest(t, http.MethodGet, srv.URL+"/api/conversations/"+c.ID+"/messages", "")
	if msgsResp.StatusCode != http.StatusOK {
		t.Fatalf("messages status = %d, want 200", msgsResp.StatusCode)
	}
	var msgs []Message
	if err := json.NewDecoder(msgsResp.Body).Decode(&msgs); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("messages len = %d, want 2 (user + assistant)", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Content != "你好" {
		t.Errorf("messages[0] = %+v, want user 你好", msgs[0])
	}
	if msgs[1].Role != "assistant" || msgs[1].Content != "fake reply" {
		t.Errorf("messages[1] = %+v, want assistant fake reply", msgs[1])
	}
}

// TestGetMessagesNotFound 验证不存在的会话返回 404
func TestGetMessagesNotFound(t *testing.T) {
	srv := newTestServer(t, nil)
	resp := doRequest(t, http.MethodGet, srv.URL+"/api/conversations/missing/messages", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	assertErrorBody(t, resp)
}

// TestDeleteConversation 验证 DELETE 返回 204，重复删除返回 404
func TestDeleteConversation(t *testing.T) {
	srv := newTestServer(t, nil)
	c := createConversation(t, srv)

	resp := doRequest(t, http.MethodDelete, srv.URL+"/api/conversations/"+c.ID, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", resp.StatusCode)
	}

	// 删除后消息接口应 404
	msgsResp := doRequest(t, http.MethodGet, srv.URL+"/api/conversations/"+c.ID+"/messages", "")
	if msgsResp.StatusCode != http.StatusNotFound {
		t.Fatalf("messages after delete status = %d, want 404", msgsResp.StatusCode)
	}

	// 重复删除 404
	resp2 := doRequest(t, http.MethodDelete, srv.URL+"/api/conversations/"+c.ID, "")
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("delete twice status = %d, want 404", resp2.StatusCode)
	}
	assertErrorBody(t, resp2)
}

// TestChatSSE 验证 chat SSE 收到完整事件流：text → result(option) → done
func TestChatSSE(t *testing.T) {
	fake := &fakeRunner{preset: []ChatEvent{
		{Type: EventText, Content: "正在生成图表"},
		{Type: EventResult, Kind: "option", Option: map[string]any{"type": "bar"}},
	}}
	srv := newTestServer(t, fake)
	c := createConversation(t, srv)

	resp := doRequest(t, http.MethodPost, srv.URL+"/api/conversations/"+c.ID+"/chat", `{"content":"画个柱状图"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d, want 200", resp.StatusCode)
	}
	// 响应头校验
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}

	// 解析 SSE 事件流（data: {json}\n\n）
	events := readSSEEvents(t, resp.Body)
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3 (text/result/done)", len(events))
	}
	if events[0].Type != EventText || events[0].Content != "正在生成图表" {
		t.Errorf("events[0] = %+v", events[0])
	}
	if events[1].Type != EventResult || events[1].Kind != "option" {
		t.Errorf("events[1] = %+v, want result option", events[1])
	}
	if events[2].Type != EventDone {
		t.Errorf("events[2] = %+v, want done", events[2])
	}

	// userContent 透传给 runner
	if fake.lastContent != "画个柱状图" {
		t.Errorf("runner userContent = %q, want %q", fake.lastContent, "画个柱状图")
	}
	// 历史不含本轮 user 消息（由 Runner 追加，避免重复输入）
	if len(fake.lastHistory) != 0 {
		t.Errorf("runner history = %+v, want empty for first round", fake.lastHistory)
	}

	// 第二轮对话：历史应包含第一轮的 user/assistant，且不含第二轮的 user
	resp2 := doRequest(t, http.MethodPost, srv.URL+"/api/conversations/"+c.ID+"/chat", `{"content":"再画一个饼图"}`)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second chat status = %d, want 200", resp2.StatusCode)
	}
	io.Copy(io.Discard, resp2.Body)
	if fake.calls != 2 {
		t.Fatalf("runner calls = %d, want 2", fake.calls)
	}
	if len(fake.lastHistory) != 2 {
		t.Fatalf("second-round history len = %d, want 2 (user+assistant of round 1)", len(fake.lastHistory))
	}
	if fake.lastHistory[0].Role != schema.User || fake.lastHistory[0].Content != "画个柱状图" {
		t.Errorf("history[0] = (%q, %q)", fake.lastHistory[0].Role, fake.lastHistory[0].Content)
	}
	if fake.lastHistory[1].Role != schema.Assistant || fake.lastHistory[1].Content != "fake reply" {
		t.Errorf("history[1] = (%q, %q)", fake.lastHistory[1].Role, fake.lastHistory[1].Content)
	}

	// user 消息与 runner 返回的消息应已持久化（两轮共 4 条）
	msgsResp := doRequest(t, http.MethodGet, srv.URL+"/api/conversations/"+c.ID+"/messages", "")
	var msgs []Message
	if err := json.NewDecoder(msgsResp.Body).Decode(&msgs); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(msgs) != 4 {
		t.Fatalf("messages len = %d, want 4", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Content != "画个柱状图" {
		t.Errorf("messages[0] = %+v", msgs[0])
	}
	if msgs[1].Role != "assistant" || msgs[1].Content != "fake reply" {
		t.Errorf("messages[1] = %+v", msgs[1])
	}
	if msgs[2].Role != "user" || msgs[2].Content != "再画一个饼图" {
		t.Errorf("messages[2] = %+v", msgs[2])
	}
	if msgs[3].Role != "assistant" || msgs[3].Content != "fake reply" {
		t.Errorf("messages[3] = %+v", msgs[3])
	}
}

// TestChatEmptyContent 验证 content 为空返回 400
func TestChatEmptyContent(t *testing.T) {
	srv := newTestServer(t, nil)
	c := createConversation(t, srv)

	for _, body := range []string{`{"content":""}`, `{}`} {
		resp := doRequest(t, http.MethodPost, srv.URL+"/api/conversations/"+c.ID+"/chat", body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body %s)", resp.StatusCode, body)
		}
		assertErrorBody(t, resp)
	}
}

// TestChatConversationNotFound 验证会话不存在时 chat 返回 404（普通 JSON 错误）
func TestChatConversationNotFound(t *testing.T) {
	srv := newTestServer(t, nil)
	resp := doRequest(t, http.MethodPost, srv.URL+"/api/conversations/missing/chat", `{"content":"你好"}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	assertErrorBody(t, resp)
}

// TestChatRunError 验证 runner 出错时收到 error 事件
func TestChatRunError(t *testing.T) {
	fake := &fakeRunner{
		preset: []ChatEvent{{Type: EventText, Content: "partial"}},
		runErr: context.DeadlineExceeded,
	}
	srv := newTestServer(t, fake)
	c := createConversation(t, srv)

	resp := doRequest(t, http.MethodPost, srv.URL+"/api/conversations/"+c.ID+"/chat", `{"content":"你好"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d, want 200", resp.StatusCode)
	}
	events := readSSEEvents(t, resp.Body)
	// text → done（fake 补发）→ error
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	if events[2].Type != EventError {
		t.Errorf("events[2] = %+v, want error", events[2])
	}
}

// readSSEEvents 解析 `data: {json}\n\n` 格式的 SSE 流为 ChatEvent 列表。
func readSSEEvents(t *testing.T, body io.Reader) []ChatEvent {
	t.Helper()
	var events []ChatEvent
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev ChatEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatalf("unmarshal SSE event %q: %v", line, err)
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan SSE stream: %v", err)
	}
	return events
}

// assertErrorBody 验证错误响应体为 {"error": "..."} 形态。
func assertErrorBody(t *testing.T, resp *http.Response) {
	t.Helper()
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if body["error"] == "" {
		t.Errorf("error body = %v, want non-empty error field", body)
	}
}
