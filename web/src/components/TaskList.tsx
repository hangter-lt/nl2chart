import type { Conversation } from '../types';
import { formatRelativeTime } from '../utils';
import { TrashIcon } from './Icons';

interface Props {
  conversations: Conversation[];
  currentId: string | null;
  onSelect: (id: string) => void;
  onNew: () => void;
  onDelete: (id: string) => void;
}

/** 左侧会话（任务）列表：新建按钮 + 条目列表 + 底部状态 */
export default function TaskList({ conversations, currentId, onSelect, onNew, onDelete }: Props) {
  return (
    <aside className="sidebar" aria-label="会话列表">
      <div className="sidebar-head">
        <img className="brand-mark" src="/logo-light.svg" alt="NL2Chart" width={36} height={36} />
        <div>
          <div className="brand-name">NL2Chart</div>
          <div className="brand-sub">自然语言数据分析</div>
        </div>
      </div>

      <button className="new-task" onClick={onNew}>
        <span className="plus">＋</span> 新建任务
      </button>

      <div className="task-label">最近任务</div>
      <nav className="task-list" aria-label="任务列表">
        {conversations.length === 0 && (
          <div className="task-list-empty">暂无任务，点击上方「新建任务」开始</div>
        )}
        {conversations.map((c) => (
          <button
            key={c.id}
            className={`task-item ${c.id === currentId ? 'active' : ''}`}
            onClick={() => onSelect(c.id)}
            aria-current={c.id === currentId ? 'true' : undefined}
          >
            <span className="task-title">{c.title || '未命名任务'}</span>
            {c.preview && <span className="task-preview">{c.preview}</span>}
            <span className="task-meta">
              <span>{formatRelativeTime(c.updated_at || c.created_at)}</span>
              <span
                className="task-delete"
                role="button"
                title="删除任务"
                aria-label={`删除任务：${c.title || '未命名'}`}
                tabIndex={0}
                onClick={(e) => {
                  e.stopPropagation();
                  onDelete(c.id);
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    e.stopPropagation();
                    onDelete(c.id);
                  }
                }}
              >
                <TrashIcon />
              </span>
            </span>
          </button>
        ))}
      </nav>

      <div className="sidebar-foot">
        <span className="status-dot" /> 已连接数据源
      </div>
    </aside>
  );
}
