import { useState, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { Button } from '@/components/ui/button'

export const PAGE_SIZE = 20

// usePaged slices items into pages. The page goes back to 1 whenever key changes
// (a filter was edited), so a filter never leaves the table on an empty page.
export function usePaged<T>(items: T[], key: string) {
  const [state, setState] = useState({ key, page: 1 })
  const requested = state.key === key ? state.page : 1
  const pages = Math.max(1, Math.ceil(items.length / PAGE_SIZE))
  const page = Math.min(requested, pages)
  const slice = items.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE)
  const setPage = (p: number) => setState({ key, page: p })
  return { slice, page, pages, total: items.length, setPage }
}

// Pager is the row of page controls under a table.
export function Pager({
  page,
  pages,
  total,
  onChange,
}: {
  page: number
  pages: number
  total: number
  onChange: (p: number) => void
}) {
  if (total <= PAGE_SIZE) return null
  return (
    <nav aria-label="Страницы таблицы" className="mt-3 flex flex-wrap items-center justify-between gap-2 text-sm">
      <span className="text-muted-foreground tabular-nums">
        Страница {page} из {pages} · всего {total}
      </span>
      <div className="flex items-center gap-1">
        <Button variant="outline" size="icon-sm" aria-label="Предыдущая страница" disabled={page <= 1} onClick={() => onChange(page - 1)}>
          <ChevronLeft />
        </Button>
        <Button variant="outline" size="icon-sm" aria-label="Следующая страница" disabled={page >= pages} onClick={() => onChange(page + 1)}>
          <ChevronRight />
        </Button>
      </div>
    </nav>
  )
}

// FilterBar lays out filter controls above a table.
export function FilterBar({ children }: { children: ReactNode }) {
  return <div className="mb-3 flex flex-wrap items-end gap-3">{children}</div>
}

// SelectFilter is a native select with a visible label, so it works without JavaScript widgets.
export function SelectFilter({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: string
  options: { value: string; label: string }[]
  onChange: (v: string) => void
}) {
  const id = `filter-${label}`
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-xs text-muted-foreground">
        {label}
      </label>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-8 rounded-lg border border-input bg-background px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </div>
  )
}

// TextFilter is a search field for the URL column.
export function TextFilter({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) {
  const id = `filter-${label}`
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-xs text-muted-foreground">
        {label}
      </label>
      <input
        id={id}
        type="search"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="например, stocks"
        className="h-8 w-56 rounded-lg border border-input bg-background px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      />
    </div>
  )
}
