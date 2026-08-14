import type { ChatMsg } from '../types';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import ChartView from './ChartView';
import TableView from './TableView';
import ClarifyView from './ClarifyView';
import { ToolIcon } from './Icons';

/** 流式占位消息 id（App 中定义，用于定位正在生成的助手消息） */
export const STREAM_ID = '__stream__';

interface Props {
  /** 相邻同角色消息合并为一组共享头像（文本气泡 + 结果卡片在同一行） */
  group: ChatMsg[];
  /** 该组是否包含正在流式生成的文本 */
  streaming?: boolean;
}

/** 单条消息在组内的渲染（气泡 or 结果卡片）。
 *  payload 存在两种形态：流式 result 事件为 { option/table/raw/questions: 值 }；
 *  持久化历史消息为裸值（后端 messageFromSchema 直接存 Payload=值）。
 */
function renderItem(m: ChatMsg, streaming: boolean) {
  if (m.kind === 'option') {
    return <ChartView key={m.id} option={m.payload?.option ?? m.payload} />;
  }
  if (m.kind === 'table') {
    // 表格折叠为"原始数据"：markdown 文本内的表格为主展示，结构化结果
    // 收进折叠块避免重复渲染；展开显示渲染前的原始 JSON 结构
    return (
      <details className="raw-block" key={m.id}>
        <summary>原始数据（表格）</summary>
        <pre>{JSON.stringify(m.payload?.table ?? m.payload, null, 2)}</pre>
      </details>
    );
  }
  if (m.kind === 'clarification') {
    return <ClarifyView key={m.id} questions={m.payload?.questions ?? m.payload} />;
  }
  if (m.kind === 'raw') {
    const raw = m.payload?.raw ?? m.payload;
    return (
      <details className="raw-block" key={m.id}>
        <summary>原始数据</summary>
        <pre>{typeof raw === 'string' ? raw : JSON.stringify(raw ?? null, null, 2)}</pre>
      </details>
    );
  }
  // 普通文本气泡（可能带流式光标）：assistant 渲染 Markdown，user 保持纯文本
  return (
    <div className="bubble" key={m.id}>
      {m.role === 'assistant' ? (
        <div className="md">
          <ReactMarkdown remarkPlugins={[remarkGfm]}>{m.content}</ReactMarkdown>
          {streaming && m.id === STREAM_ID && <span className="stream-cursor" aria-hidden="true" />}
        </div>
      ) : (
        <>
          {m.content}
          {streaming && m.id === STREAM_ID && <span className="stream-cursor" aria-hidden="true" />}
        </>
      )}
    </div>
  );
}

/** 消息组渲染：user 右对齐、assistant 左对齐、tool 居中折叠 */
export default function ChatMessage({ group, streaming = false }: Props) {
  const role = group[0]?.role;

  // 带结果类型的 tool 消息（持久化历史：role=tool + kind=option 等）：
  // 与流式 result 事件一致，直接渲染结果卡片，而不是"工具执行结果"折叠块
  const first = group[0];
  if (role === 'tool' && first && ['option', 'table', 'raw', 'clarification'].includes(first.kind ?? '')) {
    return (
      <div className="msg-row assistant">
        <div className="msg-avatar assistant">NL</div>
        <div className="msg-body">{group.map((m) => renderItem(m, streaming))}</div>
      </div>
    );
  }

  if (role === 'tool') {
    return (
      <details className="tool-msg">
        <summary>
          <ToolIcon /> 工具执行结果
        </summary>
        <div className="tool-inner">{renderToolContent(group[0])}</div>
      </details>
    );
  }

  return (
    <div className={`msg-row ${role === 'user' ? 'user' : 'assistant'}`}>
      <div className={`msg-avatar ${role === 'user' ? 'user' : 'assistant'}`}>
        {role === 'user' ? '我' : 'NL'}
      </div>
      <div className="msg-body">{group.map((m) => renderItem(m, streaming))}</div>
    </div>
  );
}

/** tool 消息折叠内容：仅展示渲染结果，不展示原始 JSON */
function renderToolContent(m: ChatMsg) {
  const p = m.payload;
  if (!p) return <span>无输出</span>;
  if (p.kind === 'table' || p.table) return <TableView table={p.table ?? p} />;
  if (typeof p.text === 'string' || typeof p.summary === 'string') {
    return <span>{p.text ?? p.summary}</span>;
  }
  return <pre style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}>{JSON.stringify(p, null, 2)}</pre>;
}
