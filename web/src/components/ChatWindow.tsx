import { useEffect, useMemo, useRef, useState } from 'react';
import type { ChatMsg, Conversation } from '../types';
import type { Step } from '../api';
import ChatMessage from './ChatMessage';
import { MoreIcon, SendIcon, StopIcon, TrashIcon } from './Icons';

interface Props {
  conversation: Conversation | null;
  messages: ChatMsg[];
  /** 当前流式占位消息 id（每轮唯一）；无流式时为 null */
  streamId: string | null;
  streaming: boolean;
  loading: boolean;
  error: string | null;
  onSend: (content: string) => void;
  onStop: () => void;
}

/** 相邻同角色消息合并为一组（共享头像）。结果消息并入相邻 assistant 组。
 *  跳过无内容、无结果类型的空消息（如 assistant 的 tool_calls 声明消息：
 *  content 为空且无 kind/payload，流式时本就不显示，历史回显时同样隐藏；
 *  当前流式占位消息与带处理步骤（steps）的历史消息除外，需要渲染）。 */
function groupMessages(messages: ChatMsg[], streamId: string | null): ChatMsg[][] {
  return doGroupMessages(refineClarification(messages), streamId);
}

/** 实际分组（作用于精简后的消息列表）。
 *  回显时结果消息 role=tool（kind=table/option/raw）：并入相邻 assistant 组，
 *  让表格/图表卡片与 markdown 文本同组渲染（共享头像、紧贴文本下方），
 *  避免结果独立成带头像的气泡（流式时 result 事件本就是 assistant 角色，
 *  天然同组，此规则只为回显对齐）。 */
function doGroupMessages(messages: ChatMsg[], streamId: string | null): ChatMsg[][] {
  const groups: ChatMsg[][] = [];
  for (const m of messages) {
    const stepMsg = m as ChatMsg & { steps?: Step[] };
    if (m.id !== streamId && !m.content && !m.kind && !m.payload && !stepMsg.steps?.length) continue;
    const last = groups[groups.length - 1];
    const mergeToolIntoAssistant = m.role === 'tool' && !!m.kind && !!last && last[0].role === 'assistant';
    if (last && ((last[0].role === m.role && m.role !== 'tool') || mergeToolIntoAssistant)) {
      last.push(m);
    } else {
      groups.push([m]);
    }
  }
  return groups;
}

/** 澄清轮精简：意图澄清时，模型会把澄清问题复述成一段自然语言文本（assistant、
 *  content 非空、无 kind），同时 clarify 节点产出 kind=clarification 的结构化
 *  问题卡片。两者内容基本一致；按"改回单一文本"的决定，这里隐藏蓝色澄清卡片，
 *  保留复述文本（原始消息自带处理步骤），避免重复展示。
 *  注意：只有"同轮内存在澄清卡片"时才隐藏该卡片；表格/图表轮（tool 消息带
 *  kind=option/table/raw）没有澄清卡片，不做任何处理，避免误删其他消息。
 *  按 user 消息为界划分轮次。 */
function refineClarification(messages: ChatMsg[]): ChatMsg[] {
  const out: ChatMsg[] = [];
  let i = 0;
  const n = messages.length;
  while (i < n) {
    const m = messages[i];
    out.push(m);
    if (m.role !== 'user') {
      i++;
      continue;
    }
    // 该轮结束下标（下一个 user 或结尾）
    let end = i + 1;
    while (end < n && messages[end].role !== 'user') end++;
    // 仅当本轮存在澄清卡片时，跳过该卡片（保留其他所有消息）
    const hasClarif = messages.slice(i + 1, end).some((mm) => mm.kind === 'clarification');
    for (let j = i + 1; j < end; j++) {
      if (hasClarif && messages[j].kind === 'clarification') continue;
      out.push(messages[j]);
    }
    i = end;
  }
  return out;
}

/** 聊天窗口：头部 + 消息流 + 输入区 */
export default function ChatWindow({ conversation, messages, streamId, streaming, loading, error, onSend, onStop }: Props) {
  const [draft, setDraft] = useState('');
  const listRef = useRef<HTMLDivElement>(null);
  const taRef = useRef<HTMLTextAreaElement>(null);

  const groups = useMemo(() => groupMessages(messages, streamId), [messages, streamId]);
  const isEmpty = !loading && messages.length === 0;

  // 新消息 / 流式增量时滚动到底部
  useEffect(() => {
    const el = listRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [messages, streaming]);

  const autoResize = () => {
    const ta = taRef.current;
    if (!ta) return;
    ta.style.height = 'auto';
    ta.style.height = Math.min(ta.scrollHeight, 160) + 'px';
  };

  const submit = () => {
    const content = draft.trim();
    if (!content || streaming) return;
    onSend(content);
    setDraft('');
    requestAnimationFrame(() => {
      if (taRef.current) taRef.current.style.height = 'auto';
      taRef.current?.focus();
    });
  };

  return (
    <main className="chat" aria-label="聊天窗口">
      <header className="chat-head">
        <div>
          <div className="chat-head-title">{conversation?.title || '新对话'}</div>
          <div className="chat-head-sub">共 {messages.length} 条消息</div>
        </div>
        <div className="chat-head-actions">
          <button className="icon-btn" title="清空对话（开发中）" aria-label="清空对话" disabled>
            <TrashIcon />
          </button>
          <button className="icon-btn" title="更多操作" aria-label="更多操作">
            <MoreIcon />
          </button>
        </div>
      </header>

      {error && <div className="error-banner" role="alert">{error}</div>}

      <div className="message-list" ref={listRef} id="messageList">
        {loading && messages.length === 0 && <div className="loading-box">加载中…</div>}

        {isEmpty && (
          <div className="empty-state">
            <div className="empty-illust">📊</div>
            <div className="empty-title">描述你想分析的数据</div>
            <div className="empty-desc">
              例如：统计近6个月华东区各产品的销售额，我会为你生成图表、表格或数据分析结果。
            </div>
          </div>
        )}

        {groups.map((g) => (
          <ChatMessage
            key={g[0].id}
            group={g}
            streamId={streamId}
            streaming={streaming && g.some((m) => m.id === streamId)}
          />
        ))}
      </div>

      <footer className="composer">
        <div className="composer-box">
          <textarea
            ref={taRef}
            rows={1}
            placeholder="描述你想分析的数据，例如：统计近6个月华东区各产品的销售额…"
            aria-label="输入你的问题"
            value={draft}
            disabled={streaming}
            onChange={(e) => { setDraft(e.target.value); autoResize(); }}
            onKeyDown={(e) => {
              // Enter 发送、Shift+Enter 换行（兼容中文输入法组合态）
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                submit();
              }
            }}
          />
          {streaming ? (
            <button className="stop-btn" onClick={onStop} title="停止生成" aria-label="停止生成">
              <StopIcon />
            </button>
          ) : (
            <button className="send-btn" onClick={submit} disabled={!draft.trim()} aria-label="发送">
              <SendIcon />
            </button>
          )}
        </div>
        <div className="composer-hint">NL2Chart 支持图表、表格与数据分析结果 · 模型生成内容仅供参考</div>
      </footer>
    </main>
  );
}
