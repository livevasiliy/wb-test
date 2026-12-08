export function fmtTime(iso?: string): string {
  if (!iso || iso.startsWith('0001-01-01')) return '—'
  return new Date(iso).toLocaleString('ru-RU', { dateStyle: 'short', timeStyle: 'medium' })
}

export function fmtBytes(n: number): string {
  if (n < 1024) return `${n} Б`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} КБ`
  return `${(n / 1024 / 1024).toFixed(1)} МБ`
}

export function shortHash(h?: string): string {
  return h ? h.slice(0, 12) : '—'
}

export function sourceLabel(s: string): string {
  return s === 'file' ? 'файл' : s === 'fallback' ? 'остаток 1 (fallback)' : s
}
