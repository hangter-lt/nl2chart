import { useCallback, useEffect, useRef, useState } from 'react';
import type { ChatMsg, Conversation } from './types';
import { chatStream, createConversation, deleteConversation, getMessages, listConversations, type Step } from './api';
import TaskList from './components/TaskList';
import ChatWindow from './components/ChatWindow';

/** 消息模型扩展：assistant 流式占位消息在生成期间携带处理步骤；
 *  结束轮由后端把 steps 持久化到最后一条 assistant 消息上，切换会话后可回显 */
type ChatMsgWithSteps = ChatMsg & { steps?: Step[] };

/** 丢弃只有 start 没有对应 end/error 的步骤（中断轮次残留的“进行中”节点）；
 *  无变化时返回原引用，便于调用方判断是否更新。 */
function trimDanglingSteps(steps: Step[] | undefined): Step[] | undefined {
  if (!steps || steps.length === 0) return steps;
  const completed = new Set(steps.filter((s) => s.phase !== 'start').map((s) => s.node));
  const kept = steps.filter((s) => s.phase !== 'start' || completed.has(s.node));
  return kept.length === steps.length ? steps : kept;
}

/** 历史回显重排：同一轮（user 消息为界）内把 assistant 文本消息移到
 *  tool 结果之前，与流式展示顺序（文本在上、结果卡片在下）保持一致。
 *  持久化顺序是供对话重放的语义顺序（tool_calls→tool→assistant），
 *  不能改动，这里只在前端展示层调整。 */
function reorderHistoryForDisplay(msgs: ChatMsg[]): ChatMsg[] {
  const out: ChatMsg[] = [];
  let round: ChatMsg[] = [];
  const flush = () => {
    if (round.length === 0) return;
    const isText = (m: ChatMsg) =>
      m.role === 'assistant' && (m.content !== '' || ((m as ChatMsgWithSteps).steps?.length ?? 0) > 0);
    out.push(...round.filter(isText), ...round.filter((m) => !isText(m)));
    round = [];
  };
  for (const m of msgs) {
    if (m.role === 'user') {
      flush();
      out.push(m);
    } else {
      round.push(m);
    }
  }
  flush();
  return out;
}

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
  const [messages, setMessages] = useState<ChatMsgWithSteps[]>([]);
  const [streaming, setStreaming] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  /** 当前流式占位消息 id（每轮唯一，供光标渲染与空消息跳过判断） */
  const [streamId, setStreamId] = useState<string | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const seqRef = useRef(0);
  /** 当前流式占位消息 id 的引用（stopStreaming/onError 中断时需要据此清理占位步骤） */
  const streamIdRef = useRef<string | null>(null);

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

  /** 停止当前流式生成（保留已生成内容，并清理中断残留的“进行中”步骤） */
  const stopStreaming = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    const sid = streamIdRef.current;
    if (sid) {
      // 中断轮次的最后一个节点只有 start 没有 end/error，展开后仍显示
      // “进行中”；去掉这类残留节点，避免当前会话内出现永远进行中的假象
      setMessages((ms) =>
        ms.map((m) => {
          if (m.id !== sid) return m;
          const trimmed = trimDanglingSteps(m.steps);
          return trimmed === m.steps ? m : { ...m, steps: trimmed };
        }),
      );
    }
    streamIdRef.current = null;
    setStreaming(false);
    setStreamId(null);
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
        setMessages(reorderHistoryForDisplay(msgs));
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
              .then((msgs) => setMessages(reorderHistoryForDisplay(msgs)))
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

      // 每轮生成唯一占位消息 id，避免与上一轮保留的流式消息 id 冲突（否则
      // 按 id 匹配会同时命中新旧两条消息，导致旧轮内容/步骤被覆盖）
      const sid = `stream-${Date.now()}`;
      setMessages((ms) => [
        ...ms,
        { id: `u-${Date.now()}`, role: 'user', content },
        { id: sid, role: 'assistant', content: '', steps: [] },
      ]);
      setStreamId(sid);
      streamIdRef.current = sid;
      setStreaming(true);
      setError(null);

      const ctrl = chatStream(cid, content, {
        onText: (text) => {
          setMessages((ms) =>
            ms.map((m) => (m.id === sid ? { ...m, content: m.content + text } : m)),
          );
        },
        onResult: (evt) => {
          seqRef.current += 1;
          const msg = sseResultToMsg(evt, seqRef.current);
          setMessages((ms) => [...ms, msg]);
        },
        onProgress: (step) => {
          // 步骤事件：实时更新当前轮占位消息上的 steps（不可变更新）
          setMessages((ms) =>
            ms.map((m) => {
              if (m.id !== sid) return m;
              // 历史消息可能无 steps 字段，视为空列表
              const steps = m.steps ?? [];
              const idx = steps.findIndex((s) => s.node === step.node);
              let next: Step[];
              if (step.phase === 'start') {
                // start：同 node 已存在则重置（duration 归零），否则追加新步骤
                const fresh: Step = { node: step.node, phase: 'start', duration_ms: 0 };
                next = idx !== -1 ? steps.map((s, i) => (i === idx ? fresh : s)) : [...steps, fresh];
              } else {
                // end / error：同 node 已存在则更新为最终状态，否则追加
                next = idx !== -1 ? steps.map((s, i) => (i === idx ? { ...step } : s)) : [...steps, { ...step }];
              }
              return { ...m, steps: next };
            }),
          );
        },
        onDone: () => {
          // 占位消息：无文本且无步骤（纯结果场景）则移除；否则保留文本或步骤
          setMessages((ms) => {
            const ph = ms.find((m) => m.id === sid);
            if (ph && ph.content.trim() === '' && !ph.steps?.length) return ms.filter((m) => m.id !== sid);
            return ms;
          });
          streamIdRef.current = null;
          setStreaming(false);
          setStreamId(null);
          // 完成后刷新会话列表（更新 preview / message_count / 排序）
          void refreshList();
        },
        onError: (msg) => {
          setMessages((ms) => {
            const ph = ms.find((m) => m.id === sid);
            if (ph) {
              const prefix = ph.content.trim() ? ph.content + '\n\n' : '';
              // 出错时同样清理未收尾的“进行中”节点
              const trimmed = trimDanglingSteps(ph.steps);
              return ms.map((m) => (m.id === sid ? { ...m, content: `${prefix}⚠️ ${msg}`, steps: trimmed } : m));
            }
            return [...ms, { id: `e-${Date.now()}`, role: 'assistant', content: `⚠️ ${msg}` }];
          });
          streamIdRef.current = null;
          setStreaming(false);
          setStreamId(null);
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
        streamId={streamId}
        streaming={streaming}
        loading={loading}
        error={error}
        onSend={(c) => void handleSend(c)}
        onStop={stopStreaming}
      />
    </div>
  );
}
