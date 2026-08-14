import { useCallback, useEffect, useRef, useState } from 'react';
import type { ChatMsg, Conversation } from './types';
import { chatStream, createConversation, deleteConversation, getMessages, listConversations } from './api';
import TaskList from './components/TaskList';
import ChatWindow from './components/ChatWindow';
import { STREAM_ID } from './components/ChatMessage';

/** SSE result 事件 → 前端消息模型（result 消息无文本，content 为空串） */
function sseResultToMsg(evt: any, seq: number): ChatMsg {
  const { type: _t, kind, ...rest } = evt;
  if (kind === 'option') {
    return { id: `r-${seq}`, role: 'assistant', content: '', kind, payload: { option: rest.option } };
  }
  if (kind === 'table') {
    return { id: `r-${seq}`, role: 'assistant', content: '', kind, payload: { table: rest.table } };
  }
  if (kind === 'raw') {
    return { id: `r-${seq}`, role: 'assistant', content: '', kind, payload: { raw: rest.raw } };
  }
  if (kind === 'clarification') {
    return { id: `r-${seq}`, role: 'assistant', content: '', kind, payload: { questions: rest.questions } };
  }
  return { id: `r-${seq}`, role: 'assistant', content: '', kind, payload: rest };
}

export default function App() {
  const [conversations, setConversations] = useState<Conversation[]>([]);
  const [currentId, setCurrentId] = useState<string | null>(null);
  const [messages, setMessages] = useState<ChatMsg[]>([]);
  const [streaming, setStreaming] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const seqRef = useRef(0);

  const currentConv = conversations.find((c) => c.id === currentId) ?? null;

  /** 加载会话列表 */
  const refreshList = useCallback(async () => {
    try {
      const list = await listConversations();
      setConversations(list);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载会话列表失败');
    }
  }, []);

  useEffect(() => {
    void refreshList();
  }, [refreshList]);

  /** 停止当前流式生成（保留已生成内容） */
  const stopStreaming = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStreaming(false);
  }, []);

  /** 切换会话：GET 消息并渲染 */
  const handleSelect = useCallback(
    async (id: string) => {
      if (id === currentId) return;
      stopStreaming();
      setCurrentId(id);
      setMessages([]);
      setLoading(true);
      try {
        const msgs = await getMessages(id);
        setMessages(msgs);
        setError(null);
      } catch (err) {
        setError(err instanceof Error ? err.message : '加载消息失败');
      } finally {
        setLoading(false);
      }
    },
    [currentId, stopStreaming],
  );

  /** 新建会话：切换到空窗口 */
  const handleNew = useCallback(async () => {
    stopStreaming();
    try {
      const conv = await createConversation();
      setConversations((list) => [conv, ...list]);
      setCurrentId(conv.id);
      setMessages([]);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建会话失败');
    }
  }, [stopStreaming]);

  /** 删除会话：删除当前会话后自动切换到最近会话或空态 */
  const handleDelete = useCallback(
    async (id: string) => {
      stopStreaming();
      try {
        await deleteConversation(id);
      } catch (err) {
        setError(err instanceof Error ? err.message : '删除会话失败');
        return;
      }
      setConversations((list) => {
        const next = list.filter((c) => c.id !== id);
        if (id === currentId) {
          const fallback = next[0] ?? null;
          setCurrentId(fallback?.id ?? null);
          if (fallback) {
            void getMessages(fallback.id)
              .then((msgs) => setMessages(msgs))
              .catch(() => setMessages([]));
          } else {
            setMessages([]);
          }
        }
        return next;
      });
    },
    [currentId, stopStreaming],
  );

  /** 发送消息：追加 user 气泡 → 进入流式 → SSE 事件累积 */
  const handleSend = useCallback(
    async (content: string) => {
      let convId = currentId;
      // 无会话时先自动创建
      if (!convId) {
        try {
          const conv = await createConversation();
          setConversations((list) => [conv, ...list]);
          setCurrentId(conv.id);
          convId = conv.id;
        } catch (err) {
          setError(err instanceof Error ? err.message : '创建会话失败');
          return;
        }
      }
      const cid = convId!;

      setMessages((ms) => [
        ...ms,
        { id: `u-${Date.now()}`, role: 'user', content },
        { id: STREAM_ID, role: 'assistant', content: '' },
      ]);
      setStreaming(true);
      setError(null);

      const ctrl = chatStream(cid, content, {
        onText: (text) => {
          setMessages((ms) =>
            ms.map((m) => (m.id === STREAM_ID ? { ...m, content: m.content + text } : m)),
          );
        },
        onResult: (evt) => {
          seqRef.current += 1;
          const msg = sseResultToMsg(evt, seqRef.current);
          setMessages((ms) => [...ms, msg]);
        },
        onDone: () => {
          // 占位消息若为空（纯结果场景）则移除，否则保留为最终文本
          setMessages((ms) => {
            const ph = ms.find((m) => m.id === STREAM_ID);
            if (ph && ph.content.trim() === '') return ms.filter((m) => m.id !== STREAM_ID);
            return ms;
          });
          setStreaming(false);
          // 完成后刷新会话列表（更新 preview / message_count / 排序）
          void refreshList();
        },
        onError: (msg) => {
          setMessages((ms) => {
            const ph = ms.find((m) => m.id === STREAM_ID);
            if (ph) {
              const prefix = ph.content.trim() ? ph.content + '\n\n' : '';
              return ms.map((m) => (m.id === STREAM_ID ? { ...m, content: `${prefix}⚠️ ${msg}` } : m));
            }
            return [...ms, { id: `e-${Date.now()}`, role: 'assistant', content: `⚠️ ${msg}` }];
          });
          setStreaming(false);
        },
      });
      abortRef.current = ctrl;
    },
    [currentId, refreshList],
  );

  return (
    <div className="app">
      <TaskList
        conversations={conversations}
        currentId={currentId}
        onSelect={(id) => void handleSelect(id)}
        onNew={() => void handleNew()}
        onDelete={(id) => void handleDelete(id)}
      />
      <ChatWindow
        conversation={currentConv}
        messages={messages}
        streaming={streaming}
        loading={loading}
        error={error}
        onSend={(c) => void handleSend(c)}
        onStop={stopStreaming}
      />
    </div>
  );
}
