/**
 * 共享类型定义：后端 API 契约（B4 HTTP API 服务，并行实现中）
 * 详见任务契约：POST/GET/DELETE /api/conversations、GET messages、POST chat（SSE）
 */

/** 会话（任务） */
export interface Conversation {
  id: string;
  title: string;
  created_at: string;
  updated_at: string;
  preview?: string;
  message_count?: number;
}

/** 消息角色 */
export type ChatRole = 'user' | 'assistant' | 'tool';

/** 前端消息模型：SSE result 事件会转成 kind + payload */
export interface ChatMsg {
  id: string;
  role: ChatRole;
  content: string;
  kind?: string;
  payload?: any;
}

/** SSE 事件（按后端契约逐字段声明，便于转消息模型） */
export interface SSEEventText {
  type: 'text';
  content: string;
}
export interface SSEEventResult {
  type: 'result';
  kind: 'option' | 'table' | 'raw' | 'clarification' | string;
  option?: any;
  table?: any;
  raw?: any;
  questions?: any[];
  [key: string]: any;
}
export interface SSEEventDone {
  type: 'done';
}
export interface SSEEventError {
  type: 'error';
  message: string;
}

export type SSEEvent = SSEEventText | SSEEventResult | SSEEventDone | SSEEventError;
