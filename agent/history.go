package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"nl2chart/pipeline"
)

// chatRequest 是 nl2chart 工具的入参结构，用于解析与重写模型生成的工具参数。
type chatRequest struct {
	NL      string        `json:"nl"`
	History []pipeline.QA `json:"history,omitempty"`
}

// conversationInfo 表示当前请求段内提取的上下文。
type conversationInfo struct {
	firstUser string        // 当前段的首条用户请求
	hist      []pipeline.QA // 当前段内累积的澄清问答
}

// historyEnrichHandler 在模型声明调用 nl2chart 工具后、工具真正执行前，
// 从会话消息自动重建完整上下文（原始请求 nl + 澄清问答 history）并注入
// 工具参数，避免模型只携带最新回答导致 pipeline 语义不完整。
type historyEnrichHandler struct {
	*adk.BaseChatModelAgentMiddleware
}

// newHistoryEnrichHandler 创建历史补全处理器。
func newHistoryEnrichHandler() *historyEnrichHandler {
	return &historyEnrichHandler{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}}
}

// AfterModelRewriteState 在模型响应生成后检查其声明的 nl2chart 工具调用，
// 若会话中存在澄清轮次则重建并重写工具参数。
func (h *historyEnrichHandler) AfterModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if len(state.Messages) == 0 {
		return ctx, state, nil
	}
	last := state.Messages[len(state.Messages)-1]
	if len(last.ToolCalls) == 0 {
		return ctx, state, nil
	}

	for i := range last.ToolCalls {
		tc := &last.ToolCalls[i]
		if tc.Function.Name != toolName {
			continue
		}
		rewritten, err := enrichArguments(state.Messages, tc.Function.Arguments)
		if err != nil {
			return ctx, state, err
		}
		tc.Function.Arguments = rewritten
	}
	return ctx, state, nil
}

// enrichArguments 从完整会话消息按请求段重建 nl2chart 工具参数：
//   - 段内存在澄清轮次（澄清后续轮）时，模型 nl 若是回答片段则回退为段内首条
//     用户请求（见 needNlFallback），并把段内澄清问答补进 history；
//   - 段内无澄清（首轮或新请求）时，nl 以模型为准，剥离模型显式携带的 history。
func enrichArguments(messages []*schema.Message, argsJSON string) (string, error) {
	conv := buildConversation(messages)
	if len(conv.hist) == 0 {
		return stripHistory(argsJSON)
	}

	var req chatRequest
	if err := json.Unmarshal([]byte(argsJSON), &req); err != nil {
		return "", fmt.Errorf("history: unmarshal tool arguments: %w", err)
	}
	if needNlFallback(req.NL, conv.firstUser) {
		req.NL = conv.firstUser
	}
	req.History = conv.hist

	b, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("history: marshal rewritten arguments: %w", err)
	}
	return string(b), nil
}

// stripHistory 剥离模型在新请求上显式携带的 history，避免旧上下文污染新请求。
func stripHistory(argsJSON string) (string, error) {
	var req chatRequest
	if err := json.Unmarshal([]byte(argsJSON), &req); err != nil {
		return "", fmt.Errorf("history: unmarshal tool arguments: %w", err)
	}
	if len(req.History) == 0 {
		return argsJSON, nil
	}
	req.History = nil
	b, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("history: marshal stripped arguments: %w", err)
	}
	return string(b), nil
}

// buildConversation 按请求段遍历会话消息，提取当前段的首条用户请求与澄清问答
// 历史。段边界为工具结果消息 kind=option（图表产出）；段内 tool 消息含 questions
// 时，紧随其后的用户消息视为对该澄清的回答，除非该消息是放弃/换话题表述
// （见 isAbandonMessage），此时整条消息按新请求处理、不记入问答历史。
func buildConversation(messages []*schema.Message) conversationInfo {
	var conv conversationInfo
	pendingQ := ""
	for _, m := range messages {
		switch m.Role {
		case schema.User:
			content := strings.TrimSpace(m.Content)
			if content == "" {
				continue
			}
			switch {
			case pendingQ != "" && isAbandonMessage(content):
				// 用户忽略澄清问题直接换话题（如"算了，统计华南区销售额"）：
				// 不把该消息记为澄清回答，清除 pendingQ 并重置段上下文，
				// 去语气词后的内容作为新请求开启新段。
				pendingQ = ""
				conv.hist = nil
				conv.firstUser = stripAbandonMarker(content)
			case pendingQ != "":
				conv.hist = append(conv.hist, pipeline.QA{Question: pendingQ, Answer: content})
				pendingQ = ""
			case conv.firstUser == "":
				conv.firstUser = content
			}
		case schema.Tool:
			// 任何产出类结果（图表/表格/直接结果）都视为段边界：重置段上下文，
			// 避免下一轮新请求被误判为对上一段澄清的回答。
			switch toolKind(m.Content) {
			case string(pipeline.OutputOption), string(pipeline.OutputTable), string(pipeline.OutputRaw):
				conv.firstUser = ""
				conv.hist = nil
				pendingQ = ""
				continue
			}
			if qs := parseQuestions(m.Content); len(qs) > 0 {
				pendingQ = strings.Join(qs, "；")
			}
		}
	}
	return conv
}

// parseQuestions 解析工具结果消息中的澄清问题列表。
func parseQuestions(content string) []string {
	var out struct {
		Questions []string `json:"questions"`
	}
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return nil
	}
	return out.Questions
}

// abandonMarkers 用户放弃当前澄清问题、直接换话题的语气词前缀。
var abandonMarkers = []string{"算了", "换一个", "换个", "不用了", "不要了", "不问了"}

// isAbandonMessage 判断用户消息是否以放弃/换话题语气词开头，用于区分
// "对澄清问题的回答"与"忽略澄清问题直接换话题"。启发式无法覆盖所有表达，
// 误判时 pipeline 会重新澄清兜底（多一轮问答）。
func isAbandonMessage(content string) bool {
	for _, marker := range abandonMarkers {
		if strings.HasPrefix(content, marker) {
			return true
		}
	}
	return false
}

// stripAbandonMarker 去掉放弃/换话题语气词前缀，剩余内容作为新请求。
func stripAbandonMarker(content string) string {
	for _, marker := range abandonMarkers {
		if strings.HasPrefix(content, marker) {
			return strings.TrimLeft(strings.TrimPrefix(content, marker), " ，,、。！!？?")
		}
	}
	return content
}

// minNLOverlapRatio 判定模型 nl 与段内原始请求存在实质内容重叠的比例下限。
// 上下文改写出的完整请求（如"统计2025年全年的销售类别"）会保留原始请求的
// 大部分关键词（重叠率高），而纯回答片段（如"近6个月，按区域"）几乎不与
// 原始请求共享字符（重叠率低）。
const minNLOverlapRatio = 0.3

// distinctChars 返回字符串去重后的字符集合。
func distinctChars(s string) map[rune]bool {
	set := make(map[rune]bool)
	for _, r := range s {
		set[r] = true
	}
	return set
}

// overlapRatio 计算 nl 与 firstUser 的公共字符占比：共享去重字符数除以两者
// 去重字符数较小者。中文改写请求通常保留原始请求的关键词，片段则不然。
func overlapRatio(nl, firstUser string) float64 {
	nlSet := distinctChars(nl)
	userSet := distinctChars(firstUser)
	shared := 0
	for r := range nlSet {
		if userSet[r] {
			shared++
		}
	}
	denom := len(nlSet)
	if len(userSet) < denom {
		denom = len(userSet)
	}
	if denom == 0 {
		return 0
	}
	return float64(shared) / float64(denom)
}

// needNlFallback 判断是否需要把模型 nl 回退为段内原始请求。
// 仅当模型 nl 明显是回答片段（空，或与段内原始请求缺乏实质内容重叠）时
// 才回退；上下文改写合并出的完整请求（如"统计2025年全年的销售类别"）予以
// 保留，避免好改写被丢弃。误判时 pipeline 会依据补全的 history 重新澄清兜底。
func needNlFallback(nl, firstUser string) bool {
	if strings.TrimSpace(nl) == "" {
		return true
	}
	return overlapRatio(nl, firstUser) < minNLOverlapRatio
}

// toolKind 解析工具结果消息中的输出类型（option/clarification）。
func toolKind(content string) string {
	var out struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return ""
	}
	return out.Kind
}
