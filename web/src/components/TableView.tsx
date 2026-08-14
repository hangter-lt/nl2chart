interface TablePayload {
  title?: string;
  columns?: string[];
  rows?: any[][];
  total_count?: number;
  truncated?: boolean;
}

/** 表格结果卡片：table:{columns, rows, ...}，行数截断时显示提示 */
export default function TableView({ table }: { table: TablePayload | undefined }) {
  const columns: string[] = table?.columns ?? [];
  const rows: any[][] = table?.rows ?? [];
  const total = table?.total_count;
  const truncated = table?.truncated;
  const showNote = truncated === true || (typeof total === 'number' && total > rows.length);

  return (
    <div className="result-card">
      <div className="result-card-head">
        <span className="result-card-title">{table?.title || '查询结果'}</span>
        <span className="result-card-tag">表格</span>
      </div>
      <div className="table-scroll">
        {rows.length === 0 ? (
          <div className="table-note">无数据</div>
        ) : (
          <table className="data">
            <thead>
              <tr>
                {columns.map((c, i) => (
                  <th key={i}>{c}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={i}>
                  {columns.map((_c, j) => (
                    <td key={j}>{formatCell(r[j])}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      {showNote && (
        <div className="table-note">
          共 {typeof total === 'number' ? total : `${rows.length}+`} 行，仅展示前 {rows.length} 行
        </div>
      )}
    </div>
  );
}

function formatCell(v: unknown): string {
  if (v === null || v === undefined) return '—';
  if (typeof v === 'object') return JSON.stringify(v);
  return String(v);
}
