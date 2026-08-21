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

/** 节点进行中 → 一句用户可读的动作说明（未知节点回退 node + 进行中） */
const NODE_RUNNING_TEXT: Record<string, string> = {
  clarify: '正在理解你的意图…',
  nl2sql: '正在生成查询 SQL…',
  execute: '正在执行查询…',
  gen_queries: '正在拆解取数查询…',
  fetch_data: '正在预取数据…',
  gen_analysis: '正在生成分析脚本…',
  sandbox_exec: '正在沙箱中运行脚本…',
  option_gen: '正在生成图表配置…',
};

/** 图表类型 → 中文名（option_gen 摘要用，未知类型回退原值） */
const CHART_TYPE_LABELS: Record<string, string> = {
  bar: '柱状图',
  line: '折线图',
  pie: '饼图',
  scatter: '散点图',
  funnel: '漏斗图',
  radar: '雷达图',
  area: '面积图',
  gauge: '仪表盘',
  candlestick: 'K线图',
  boxplot: '箱线图',
};

/** 摘要视图：oneLine 默认可见；detail 为 Markdown 文本，为空时无展开按钮 */
interface StepSummaryView {
  oneLine: string;
  detail?: string;
}

function asRecord(v: unknown): Record<string, any> | null {
  return v != null && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, any>) : null;
}

function asArray(v: unknown): any[] {
  return Array.isArray(v) ? v : [];
}

function asStr(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

/** 兼容两种 SQL summary 形态：直接字符串，或 {data_source, sql} 对象 */
function sqlText(v: unknown): string {
  if (typeof v === 'string') return v;
  const o = asRecord(v);
  if (o) return asStr(o.sql);
  return '';
}

/** 兼容脚本 summary 形态：直接字符串，或 {script/code/source} 对象 */
function scriptText(v: unknown): string {
  if (typeof v === 'string') return v;
  const o = asRecord(v);
  if (o) return asStr(o.script ?? o.code ?? o.source);
  return '';
}

function asNum(v: unknown): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : 0;
}

/** 按 rune 计数，避免截断多字节字符（与后端 truncateStr 口径一致） */
function runeLen(s: string): number {
  return Array.from(s).length;
}

function truncate(s: string, max: number): string {
  return runeLen(s) <= max ? s : Array.from(s).slice(0, max).join('') + '…';
}

/** 生成带语言的 Markdown 代码块，供详情用 ReactMarkdown 渲染 */
function codeBlock(lang: string, content: string): string {
  return '```' + lang + '\n' + content + '\n```';
}

/** 从 ECharts title 字段（string 或 {text,subtext}）提取标题文本 */
function titleText(v: unknown): string {
  if (typeof v === 'string') return v;
  const o = asRecord(v);
  if (o) return asStr(o.text ?? o.subtext ?? '');
  return '';
}

/** 把 {columns, rows 预览} 转成 GFM markdown 表格，供详情用 ReactMarkdown 渲染 */
function tableMd(columns: string[], rows: any[][]): string {
  const esc = (v: unknown) => String(v ?? '').replace(/\|/g, '\\|').replace(/\r?\n/g, ' ');
  const head = `| ${columns.map(esc).join(' | ')} |`;
  const sep = `| ${columns.map(() => '---').join(' | ')} |`;
  const body = rows.map((r) => `| ${columns.map((_c, i) => esc(r[i])).join(' | ')} |`).join('\n');
  return [head, sep, body].join('\n');
}

/** 按节点把后端下发的结构化 summary 转成“一行摘要 + 可选详情”。
 *  原则：一行摘要短、不含长 SQL/脚本；长内容放 detail，由前端截断 + 折叠展示。 */
function formatNodeSummary(node: string, summary: unknown): StepSummaryView {
  switch (node) {
    case 'clarify': {
      const o = asRecord(summary);
      if (o && o.clear === true) return { oneLine: '意图已明确' };
      const questions = asArray(o?.questions).map((q) => asStr(q)).filter(Boolean);
      if (questions.length > 0) {
        return {
          oneLine: `需要澄清 ${questions.length} 个问题`,
          detail: questions.map((q, i) => `${i + 1}. ${q}`).join('\n'),
        };
      }
      return { oneLine: '意图澄清完成' };
    }
    case 'nl2sql': {
      const o = asRecord(summary);
      const sql = sqlText(o?.sql);
      const reason = asStr(o?.reason);
      const attempts = asNum(o?.attempts);
      let oneLine = sql ? `已生成 SQL（约 ${runeLen(sql)} 字）` : '已生成 SQL';
      if (attempts > 1) oneLine += `，重试 ${attempts - 1} 次`;
      const parts: string[] = [];
      if (sql) parts.push(codeBlock('sql', sql));
      if (reason) parts.push(`生成理由：${truncate(reason, 500)}`);
      return { oneLine, detail: parts.length ? parts.join('\n\n') : undefined };
    }
    case 'execute': {
      const o = asRecord(summary);
      if (o && o.result === null) return { oneLine: '查询无结果' };
      const columns = asArray(o?.columns).map((c) => asStr(c)).filter(Boolean);
      const rows = asArray(o?.rows);
      const total = asNum(o?.total_count);
      const truncated = o?.truncated === true;
      let oneLine = rows.length
        ? `查询到 ${total} 行，预览 ${rows.length} 行`
        : `查询到 ${total} 行 × ${columns.length} 列`;
      if (truncated) oneLine += '（已截断）';
      const parts: string[] = [];
      if (columns.length) parts.push(`列：${columns.join('、')}`);
      if (rows.length) parts.push(tableMd(columns, rows));
      return { oneLine, detail: parts.length ? parts.join('\n\n') : undefined };
    }
    case 'gen_queries': {
      const o = asRecord(summary);
      const queries = asArray(o?.queries);
      const reason = asStr(o?.reason);
      if (queries.length === 0) {
        return { oneLine: '未拆解出查询', detail: reason ? `生成理由：${truncate(reason, 200)}` : undefined };
      }
      const detail = queries
        .map((q, i) => {
          const src = asStr(q?.data_source);
          const sql = sqlText(q?.sql);
          return `**${i + 1}. ${src || '查询'}**\n\n${codeBlock('sql', sql)}`;
        })
        .join('\n\n');
      const head = reason ? `生成理由：${truncate(reason, 200)}\n\n` : '';
      return { oneLine: `拆解为 ${queries.length} 条取数查询`, detail: head + detail };
    }
    case 'fetch_data': {
      const o = asRecord(summary);
      const q = o?.queries;
      if (typeof q === 'string') return { oneLine: q };
      const queries = asArray(q);
      if (queries.length === 0) return { oneLine: '无预取数据' };
      const detail = queries
        .map((item, i) => {
          const name = asStr(item?.name);
          const source = asStr(item?.source);
          const columns = asArray(item?.columns);
          const total = asNum(item?.total_count);
          const label = [name, source].filter(Boolean).join(' / ');
          return `${i + 1}. ${label ? `${label}：` : ''}${columns.length} 列 × ${total} 行`;
        })
        .join('\n');
      return { oneLine: `预取 ${queries.length} 条数据`, detail };
    }
    case 'gen_analysis': {
      const o = asRecord(summary);
      const script = scriptText(o?.script);
      const reason = asStr(o?.reason);
      const oneLine = script ? `已生成分析脚本（约 ${runeLen(script)} 字）` : '未生成脚本';
      const parts: string[] = [];
      if (script) parts.push(codeBlock('python', script));
      if (reason) parts.push(`生成理由：${truncate(reason, 200)}`);
      return { oneLine, detail: parts.length ? parts.join('\n\n') : undefined };
    }
    case 'sandbox_exec': {
      const o = asRecord(summary);
      const scriptFile = asStr(o?.script_file);
      const columns = asArray(o?.columns).map((c) => asStr(c)).filter(Boolean);
      const rows = asArray(o?.rows);
      const total = asNum(o?.total_count);
      const truncated = o?.truncated === true;
      let oneLine: string;
      if (rows.length > 0 || o?.total_count != null) {
        oneLine = `脚本执行完成（${total} 行，预览 ${rows.length} 行）`;
        if (truncated) oneLine += '（已截断）';
      } else {
        oneLine = '脚本执行完成';
      }
      const parts: string[] = [];
      if (scriptFile) parts.push(`- 脚本文件：${scriptFile}`);
      if (columns.length) parts.push(`- 列：${columns.join('、')}`);
      if (rows.length) parts.push(tableMd(columns, rows));
      if (truncated) parts.push('- 结果已截断');
      return { oneLine, detail: parts.length ? parts.join('\n') : undefined };
    }
    case 'option_gen': {
      const o = asRecord(summary);
      const kind = asStr(o?.kind);
      if (kind === 'table') return { oneLine: '已生成表格结果' };
      if (kind === 'raw') return { oneLine: '已生成原始结果' };
      const option = asRecord(o?.option);
      const series = asArray(option?.series);
      const type = asStr(option?.type) || asStr(asRecord(series[0])?.type);
      const typeLabel = CHART_TYPE_LABELS[type] ?? type;
      let oneLine: string;
      if (typeLabel && series.length > 0) {
        oneLine = `已生成图表（${typeLabel}，${series.length} 个系列）`;
      } else if (typeLabel) {
        oneLine = `已生成图表（${typeLabel}）`;
      } else {
        oneLine = '已生成图表配置';
      }
      let detail: string | undefined;
      if (o?.option != null) {
        detail = codeBlock('json', JSON.stringify(o.option, null, 2));
      } else {
        const title = titleText(option?.title);
        const yAxis = option?.yAxis;
        const axisCount = Array.isArray(yAxis) ? yAxis.length : yAxis ? 1 : 0;
        const parts: string[] = [];
        if (title) parts.push(`- 标题：${title}`);
        if (typeLabel) parts.push(`- 类型：${typeLabel}`);
        if (series.length > 0) parts.push(`- 系列数：${series.length}`);
        if (axisCount > 1) parts.push(`- 双轴（${axisCount} 个 Y 轴）`);
        detail = parts.length ? parts.join('\n') : undefined;
      }
      return { oneLine, detail };
    }
    default: {
      if (summary == null) return { oneLine: '处理完成' };
      const raw = typeof summary === 'string'
        ? summary
        : JSON.stringify(summary, null, 2) ?? String(summary);
      return { oneLine: '处理完成', detail: codeBlock('json', truncate(raw, 4000)) };
    }
  }
}

/** 处理步骤列表：渲染在 assistant 气泡 markdown 下方、结果卡片上方。
 *  每个节点首行 图标 + 节点名 + 状态 + （可选）展开按钮；详情缩进到节点名下方。
 *  状态按三态展示：进行中（一句动作说明）/ 完成（一行摘要 + 耗时）/ 失败（错误信息）。
 *  同节点 start/end/error 多条事件按顺序合并为一条（取最后一条）：
 *  流式期间 onProgress 已按节点去重，但历史持久化保留了 start+end 两条，
 *  直接渲染会出现“进行中 + 已完成”重复行。 */
function StepsList({ steps }: { steps?: Step[] }) {
  // 受控展开：详情默认收起；按钮在节点名后，展开内容仍在节点下方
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
        const view = s.phase === 'end' ? formatNodeSummary(s.node, s.summary) : null;
        const errorText = s.phase === 'error' && s.summary != null ? String(s.summary) : '';
        const oneLine = view?.oneLine ?? '处理完成';
        let statusText = '处理失败';
        if (s.phase === 'start') {
          statusText = NODE_RUNNING_TEXT[s.node] ?? `${name} 进行中`;
        } else if (s.phase === 'end') {
          statusText = hasDur ? `${oneLine} · ${s.duration_ms}ms` : oneLine;
        }
        const hasDetail = !!view?.detail;
        const isOpen = hasDetail && expanded.has(s.node);
        return (
          <div className={`step step-${s.phase}`} key={i}>
            <div className="step-line">
              <span className="step-icon" aria-hidden="true" />
              <span className="step-name">{name}</span>
              <span className="step-status">{statusText}</span>
              {hasDetail && (
                <button
                  type="button"
                  className={`step-toggle${isOpen ? ' open' : ''}`}
                  onClick={() => toggle(s.node)}
                  aria-expanded={isOpen}
                  aria-label={isOpen ? '收起详情' : '展开详情'}
                  title={isOpen ? '收起详情' : '展开详情'}
                />
              )}
            </div>
            {isOpen && view?.detail && (
              <div className="step-summary md">
                <ReactMarkdown remarkPlugins={[remarkGfm]}>{view.detail}</ReactMarkdown>
              </div>
            )}
            {s.phase === 'error' && errorText && (
              <div className="step-error-msg" title={errorText}>{errorText}</div>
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
        <div className="msg-avatar assistant">
          <img src="/logo.svg" alt="NL2Chart" width={30} height={30} />
        </div>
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
      {isUser ? (
        <div className="msg-avatar user">我</div>
      ) : (
        <div className="msg-avatar assistant">
          <img src="/logo.svg" alt="NL2Chart" width={30} height={30} />
        </div>
      )}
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
