/**
 * 相对时间格式化（会话列表时间显示）
 * 规则：刚刚 / N 分钟前 / N 小时前 / 昨天 HH:MM / 日期
 */
export function formatRelativeTime(iso: string): string {
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return '';

  const now = new Date();
  const diffMs = now.getTime() - t.getTime();
  const diffMin = Math.floor(diffMs / 60_000);

  if (diffMin < 1) return '刚刚';
  if (diffMin < 60) return `${diffMin} 分钟前`;

  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24 && sameDay(t, now)) return `${diffHour} 小时前`;

  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (sameDay(t, yesterday)) return `昨天 ${pad(t.getHours())}:${pad(t.getMinutes())}`;

  if (sameDay(t, now)) return `${pad(t.getHours())}:${pad(t.getMinutes())}`;

  const sameYear = t.getFullYear() === now.getFullYear();
  return sameYear
    ? `${pad(t.getMonth() + 1)}-${pad(t.getDate())}`
    : `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}`;
}

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

function pad(n: number): string {
  return String(n).padStart(2, '0');
}
