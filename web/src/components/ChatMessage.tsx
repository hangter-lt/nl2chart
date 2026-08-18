import { Fragment, useState } from 'react';
import type { ChatMsg } from '../types';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import ChartView from './ChartView';
import TableView from './TableView';
import { ToolIcon } from './Icons';

/** 处理步骤：流式期间由后端按节点分发的事件（结束轮持久化在最后一条 assistant 消息上） */
interface Step {
  node: string;
  phase: 'start' | 'end' | 'error';
  duration_ms?: number;
  summary?: unknown;
}

/** 带可选 steps 字段的消息（历史消息/刷新后无该字段，渲染层需容忍缺失） */
type StepMsg = ChatMsg & { steps?: Step[] };

/** 步骤节点 → 中文名（未知节点回退显示原 node） */
const NODE_LABELS: Record<string, string> = {
  clarify: '意图澄清',
  nl2sql: '生成SQL',
  execute: '执行查询',
  option_gen: '生成图表',
  gen_queries: '预取查询',
  fetch_data: '预取数据',
  gen_analysis: '生成脚本',
  sandbox_exec: '执行脚本',
};

/** 处理步骤列表：渲染在 assistant 气泡 markdown 下方、结果卡片上方。
 *  每个节点两行：首行 图标 + 节点名 + 状态 + 展开按钮（列宽固定，各节点对齐）；
 *  次行（缩进到节点名下方）放展开后的摘要 / 错误信息，避免跟在节点名后错位。
 *  同节点 start/end/error 多条事件按顺序合并为一条（取最后一条）：
 *  流式期间 onProgress 已按节点去重，但历史持久化保留了 start+end 两条，
 *  直接渲染会出现“进行中 + 已完成”重复行。 */
function StepsList({ steps }: { steps?: Step[] }) {
  // 受控展开：初始全部收起；按钮在节点名后，展开内容仍在节点下方
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(() => new Set());
  if (!steps || steps.length === 0) return null;
  // 合并同节点事件：每节点保留最后一条（实时 进行中 或 最终 ✓/✗）
  const merged: Step[] = [];
  const index = new Map<string, number>();
  for (const s of steps) {
    const i = index.get(s.node);
    if (i === undefined) {
      index.set(s.node, merged.length);
      merged.push(s);
    } else {
      merged[i] = s;
    }
  }
  const toggle = (node: string) =>
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(node)) next.delete(node);
      else next.add(node);
      return next;
    });
  return (
    <div className="steps">
      {merged.map((s, i) => {
        const name = NODE_LABELS[s.node] ?? s.node;
        const hasDur = s.phase === 'end' && typeof s.duration_ms === 'number' && s.duration_ms > 0;
        // summary：字符串直接展示，对象序列化为多行 JSON（供 <pre> 展示）
        const summaryText =
          s.summary == null
            ? null
            : typeof s.summary === 'string'
              ? s.summary
              : JSON.stringify(s.summary, null, 2) ?? '';
        const canExpand = s.phase === 'end' && summaryText != null && summaryText !== '';
        const isOpen = canExpand && expanded.has(s.node);
        return (
          <div className={`step step-${s.phase}`} key={i}>
            <div className="step-line">
              <span className="step-icon" aria-hidden="true" />
              <span className="step-name">{name}</span>
              <span className="step-status">
                {s.phase === 'start' && '进行中'}
                {hasDur && `(${s.duration_ms}ms)`}
              </span>
              {canExpand && (
                <button
                  type="button"
                  className={`step-toggle${isOpen ? ' open' : ''}`}
                  onClick={() => toggle(s.node)}
                  aria-expanded={isOpen}
                  aria-label={isOpen ? '收起摘要' : '展开摘要'}
                  title={isOpen ? '收起摘要' : '展开摘要'}
                />
              )}
            </div>
            {isOpen && <pre className="step-summary">{summaryText}</pre>}
            {s.phase === 'error' && summaryText != null && (
              <div className="step-error-msg" title={summaryText}>
                {summaryText}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

interface Props {
  /** 相邻同角色消息合并为一组共享头像（文本气泡 + 结果卡片在同一行） */
  group: ChatMsg[];
  /** 当前流式占位消息 id（该消息尾部的光标依赖它；无流式时为 null） */
  streamId?: string | null;
  /** 该组是否包含正在流式生成的文本 */
  streaming?: boolean;
}

/** 单条消息在组内的内容渲染（不含气泡外壳，气泡由 ChatMessage 统一包裹）。
 *  payload 存在两种形态：流式 result 事件为 { option/table/raw/questions: 值 }；
 *  持久化历史消息为裸值（后端 messageFromSchema 直接存 Payload=值）。
 *  collapseTable：该组已有 assistant 文本消息（markdown 内可能已渲染表格）时，
 *  结构化表格折叠为"原始数据"避免重复渲染；纯表格轮（无文本）直接渲染表格。 */
function renderContent(m: ChatMsg, streaming: boolean, streamId: string | null, collapseTable: boolean) {
  if (m.kind === 'option') {
    return <ChartView key={m.id} option={m.payload?.option ?? m.payload} />;
  }
  if (m.kind === 'table') {
    if (!collapseTable) {
      // 纯表格轮：结构化结果转 GFM markdown 表格内联渲染（无卡片外壳），
      // 表格即消息内容的一部分，与 markdown 融为一体
      return <InlineTable key={m.id} table={m.payload?.table ?? m.payload} />;
    }
    // markdown 文本内已渲染表格：不再展示"原始数据"折叠块，避免数据重复
    return null;
  }
  if (m.kind === 'raw') {
    // 原始数据不再以折叠块展示
    return null;
  }
  // 普通文本（可能带流式光标）：assistant 渲染 Markdown，user 保持纯文本
  return (
    <Fragment key={m.id}>
      {m.role === 'assistant' ? (
        <div className="md">
          <ReactMarkdown remarkPlugins={[remarkGfm]}>{m.content}</ReactMarkdown>
          {streaming && m.id === streamId && <span className="stream-cursor" aria-hidden="true" />}
        </div>
      ) : (
        <>
          {m.content}
          {streaming && m.id === streamId && <span className="stream-cursor" aria-hidden="true" />}
        </>
      )}
    </Fragment>
  );
}

/** 内联表格：结构化表格结果转 GFM markdown 表格渲染（无卡片外壳），
 *  使表格作为消息内容的一部分与 markdown 融为一体；行数截断时显示提示。 */
function InlineTable({ table }: { table: any }) {
  const columns: string[] = table?.columns ?? [];
  const rows: any[][] = table?.rows ?? [];
  const total = table?.total_count;
  const truncated = table?.truncated;
  if (rows.length === 0) return <div className="table-note">无数据</div>;
  const esc = (v: unknown) => String(v ?? '').replace(/\|/g, '\\|').replace(/\r?\n/g, ' ');
  const head = `| ${columns.map((c) => esc(c)).join(' | ')} |`;
  const sep = `| ${columns.map(() => '---').join(' | ')} |`;
  const body = rows.map((r) => `| ${columns.map((_c, i) => esc(r[i])).join(' | ')} |`).join('\n');
  const md = [head, sep, body].join('\n');
  const showNote = truncated === true || (typeof total === 'number' && total > rows.length);
  return (
    <div className="md inline-table">
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{md}</ReactMarkdown>
      {showNote && (
        <div className="table-note">
          共 {typeof total === 'number' ? total : `${rows.length}+`} 行，仅展示前 {rows.length} 行
        </div>
      )}
    </div>
  );
}

/** 从组内消息提取最近一条 assistant 消息携带的处理步骤（无则返回 undefined）。
 *  步骤列表在组级末尾统一渲染，使节点信息位于结果卡片（图表/表格）之下。 */
function stepsOfGroup(group: ChatMsg[]): Step[] | undefined {
  for (let i = group.length - 1; i >= 0; i--) {
    const m = group[i];
    if (m.role === 'assistant' && (m as StepMsg).steps?.length) {
      return (m as StepMsg).steps;
    }
  }
  return undefined;
}

/** 消息组渲染：user 右对齐、assistant 左对齐、tool 居中折叠 */
export default function ChatMessage({ group, streaming = false, streamId = null }: Props) {
  const role = group[0]?.role;
  // 该组是否已有 assistant 文本消息：有则 markdown 内可能已渲染表格，
  // 结构化表格折叠为"原始数据"；纯结构化结果轮（无文本）直接渲染表格
  const hasText = group.some((m) => m.role === 'assistant' && m.content.trim() !== '');
  // 处理步骤：组级末尾统一渲染，保证节点信息排在结果卡片（图表/表格）之下
  const steps = stepsOfGroup(group);

  // 带结果类型的 tool 消息（持久化历史：role=tool + kind=option 等）：
  // 与流式 result 事件一致，直接渲染结果内容，而不是"工具执行结果"折叠块
  const first = group[0];
  if (role === 'tool' && first && ['option', 'table', 'raw', 'clarification'].includes(first.kind ?? '')) {
    return (
      <div className="msg-row assistant">
        <div className="msg-avatar assistant">NL</div>
        <div className="msg-body">
          {group.map((m) => renderContent(m, streaming, streamId, hasText))}
          <StepsList steps={steps} />
        </div>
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

  const isUser = role === 'user';
  return (
    <div className={`msg-row ${isUser ? 'user' : 'assistant'}`}>
      <div className={`msg-avatar ${isUser ? 'user' : 'assistant'}`}>{isUser ? '我' : 'NL'}</div>
      <div className="msg-body">
        {/* 内容统一渲染在气泡内：文本、结果（表格/图表）在前，处理步骤收敛到尾部的流程块，
            节点信息位于结果卡片之下 */}
        <div className="bubble">
          {group.map((m) => renderContent(m, streaming, streamId, hasText))}
          <StepsList steps={steps} />
        </div>
      </div>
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
