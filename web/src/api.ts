import type { Conversation, SSEEvent } from './types';

/**
 * API 层：封装后端 HTTP 契约。
 * 开发模式下经 Vite proxy 将 /api 转发到 http://localhost:8080（Go 后端）。
 */

const BASE = '/api';

async function jsonRequest<T>(url: string, init?: RequestInit): Promise<T> {
  let resp: Response;
  try {
    resp = await fetch(url, init);
  } catch (err) {
    throw new Error('网络请求失败，请确认后端服务已启动');
  }
  if (!resp.ok) {
    let detail = '';
    try {
      const body = await resp.json();
      detail = body?.error || body?.message || '';
    } catch {
      /* 非 JSON 错误体，忽略 */
    }
    throw new Error(`请求失败（HTTP ${resp.status}）${detail ? '：' + detail : ''}`);
  }
  if (resp.status === 204) return undefined as T;
  return (await resp.json()) as T;
}

/** 创建会话 → 201 {id,title,created_at,updated_at} */
export function createConversation(): Promise<Conversation> {
  return jsonRequest<Conversation>(`${BASE}/conversations`, { method: 'POST' });
}

/** 会话列表（UpdatedAt 倒序） */
export function listConversations(): Promise<Conversation[]> {
  return jsonRequest<Conversation[]>(`${BASE}/conversations`);
}

/** 会话消息列表 */
export function getMessages(convId: string): Promise<import('./types').ChatMsg[]> {
  return jsonRequest<import('./types').ChatMsg[]>(`${BASE}/conversations/${convId}/messages`);
}

/** 删除会话 → 204 */
export function deleteConversation(convId: string): Promise<void> {
  return jsonRequest<void>(`${BASE}/conversations/${convId}`, { method: 'DELETE' });
}

/** Step 一次处理步骤（pipeline 节点过程事件） */
export interface Step {
  node: string;        // 节点名：clarify / nl2sql / execute / option_gen
  phase: 'start' | 'end' | 'error';
  duration_ms?: number;
  summary?: unknown;
}

/** chatStream 回调 */
export interface ChatStreamHandlers {
  onText?: (text: string) => void;
  onResult?: (evt: Extract<SSEEvent, { type: 'result' }>) => void;
  onProgress?: (step: Step) => void;
  onDone?: () => void;
  onError?: (message: string) => void;
}

/**
 * 流式对话：POST /api/conversations/{id}/chat，body {"content":"..."}
 *
 * 响应为 text/event-stream，每个事件一行 `data: {json}\n\n`。
 * 实现要点：
 *  - fetch POST 后读取响应 body 的 ReadableStream；
 *  - TextDecoder 增量解码，按 '\n\n' 切分事件（事件可能被 TCP 分块切散，必须累积 buffer）；
 *  - 每个数据块去掉 `data: ` 前缀后 JSON.parse，按 type 分发到 onText/onResult/onDone/onError；
 *  - 返回 AbortController，调用方用于"停止生成"（abort 时静默结束，不触发 onError）。
 */
export function chatStream(
  convId: string,
  content: string,
  handlers: ChatStreamHandlers,
): AbortController {
  const controller = new AbortController();

  (async () => {
    try {
      const resp = await fetch(`${BASE}/conversations/${convId}/chat`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ content }),
        signal: controller.signal,
      });

      if (!resp.ok) {
        let detail = '';
        try {
          detail = await resp.text();
        } catch { /* ignore */ }
        handlers.onError?.(`请求失败（HTTP ${resp.status}）${detail ? '：' + detail : ''}`);
        return;
      }
      if (!resp.body) {
        handlers.onError?.('响应不包含数据流');
        return;
      }

      const reader = resp.body.getReader();
      const decoder = new TextDecoder();
      let buffer = '';

      const dispatch = (evt: SSEEvent) => {
        // progress：实时流式期间的处理步骤过程事件（不持久化，历史会话不回放）
        // SSEEvent 联合类型未声明该 type，此处按原始结构做宽松读取
        const raw = evt as unknown as {
          type?: string;
          node: string;
          phase: 'start' | 'end' | 'error';
          duration_ms?: number;
          summary?: unknown;
        };
        if (raw.type === 'progress') {
          handlers.onProgress?.({
            node: raw.node,
            phase: raw.phase,
            duration_ms: raw.duration_ms,
            summary: raw.summary,
          });
          return;
        }
        switch (evt.type) {
          case 'text':
            handlers.onText?.(evt.content);
            break;
          case 'result':
            handlers.onResult?.(evt);
            break;
          case 'done':
            handlers.onDone?.();
            break;
          case 'error':
            handlers.onError?.(evt.message || '生成出错');
            break;
        }
      };

      // 按 '\n\n' 切分 buffer 中的完整事件并分发
      const flushBuffer = () => {
        let idx: number;
        while ((idx = buffer.indexOf('\n\n')) !== -1) {
          const raw = buffer.slice(0, idx);
          buffer = buffer.slice(idx + 2);
          const line = raw.trim();
          if (!line) continue;
          if (!line.startsWith('data:')) continue;
          const payload = line.slice(5).trim();
          if (!payload) continue;
          try {
            dispatch(JSON.parse(payload) as SSEEvent);
          } catch {
            /* 无法解析的碎片，忽略（不阻断后续事件） */
          }
        }
      };

      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        flushBuffer();
      }
      // 末尾残留（无 '\n\n' 结尾的最后一个事件）
      buffer += decoder.decode();
      flushBuffer();
    } catch (err) {
      // 用户主动中止（停止生成）时静默结束；其他网络错误上报
      if (!controller.signal.aborted) {
        const msg = err instanceof Error ? err.message : '网络异常，生成中断';
        handlers.onError?.(msg);
      }
    }
  })();

  return controller;
}
