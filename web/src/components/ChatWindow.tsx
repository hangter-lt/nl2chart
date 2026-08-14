import { useEffect, useMemo, useRef, useState } from 'react';
import type { ChatMsg, Conversation } from '../types';
import ChatMessage, { STREAM_ID } from './ChatMessage';
import { MoreIcon, SendIcon, StopIcon, TrashIcon } from './Icons';

interface Props {
  conversation: Conversation | null;
  messages: ChatMsg[];
  streaming: boolean;
  loading: boolean;
  error: string | null;
  onSend: (content: string) => void;
  onStop: () => void;
}

/** 相邻同角色消息合并为一组（共享头像；tool 消息单独成组）。
 *  跳过无内容、无结果类型的空消息（如 assistant 的 tool_calls 声明消息：
 *  content 为空且无 kind/payload，流式时本就不显示，历史回显时同样隐藏；
 *  流式占位消息 STREAM_ID 除外，需要渲染光标）。 */
function groupMessages(messages: ChatMsg[]): ChatMsg[][] {
  const groups: ChatMsg[][] = [];
  for (const m of messages) {
    if (m.id !== STREAM_ID && !m.content && !m.kind && !m.payload) continue;
    const last = groups[groups.length - 1];
    if (last && last[0].role === m.role && m.role !== 'tool') {
      last.push(m);
    } else {
      groups.push([m]);
    }
  }
  return groups;
}

/** 聊天窗口：头部 + 消息流 + 输入区 */
export default function ChatWindow({ conversation, messages, streaming, loading, error, onSend, onStop }: Props) {
  const [draft, setDraft] = useState('');
  const listRef = useRef<HTMLDivElement>(null);
  const taRef = useRef<HTMLTextAreaElement>(null);

  const groups = useMemo(() => groupMessages(messages), [messages]);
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
            streaming={streaming && g.some((m) => m.id === STREAM_ID)}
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
