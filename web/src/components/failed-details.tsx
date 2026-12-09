import { useEffect, useRef } from 'react'
import { X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { fmtTime } from '@/lib/format'
import type { Pass } from '@/types'

const FOCUSABLE = 'a[href], button:not([disabled]), input, select, textarea, [tabindex]:not([tabindex="-1"])'

// FailedDialog lists the rows of one pass that WB did not accept, each with its reason.
// While open it keeps focus inside the dialog and returns focus to the element that opened it.
export function FailedDialog({ pass, onClose }: { pass: Pass | null; onClose: () => void }) {
  const dialogRef = useRef<HTMLDivElement>(null)
  const open = pass !== null

  // Move focus in on open, restore it on close. Keyed on `open` only, so the
  // poll that refreshes `pass` does not pull focus back out of the dialog.
  useEffect(() => {
    if (!open) return
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
    dialogRef.current?.focus()
    return () => opener?.focus()
  }, [open])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose()
        return
      }
      if (e.key !== 'Tab' || !dialogRef.current) return
      const items = Array.from(dialogRef.current.querySelectorAll<HTMLElement>(FOCUSABLE))
      if (items.length === 0) return
      const first = items[0]
      const last = items[items.length - 1]
      const active = document.activeElement
      if (e.shiftKey && (active === first || active === dialogRef.current)) {
        e.preventDefault()
        last.focus()
      } else if (!e.shiftKey && active === last) {
        e.preventDefault()
        first.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])

  if (!pass) return null
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-black/30" onClick={onClose} aria-hidden="true" />
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="failed-dialog-title"
        tabIndex={-1}
        className="relative max-h-[80vh] w-full max-w-3xl overflow-y-auto rounded-xl border bg-background p-5 shadow-xl focus:outline-none"
      >
        <div className="mb-4 flex items-start justify-between gap-4">
          <div>
            <h2 id="failed-dialog-title" className="text-lg font-semibold">
              Не загружено: проход №{pass.id}
            </h2>
            <p className="text-sm text-muted-foreground">
              Завершён {fmtTime(pass.finished)}. Строк не прошло: {pass.failed.length}.
            </p>
          </div>
          <Button size="icon" variant="ghost" aria-label="Закрыть" title="Закрыть" onClick={onClose}>
            <X />
          </Button>
        </div>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="text-right">Строка</TableHead>
              <TableHead>Баркод</TableHead>
              <TableHead>Причина</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {pass.failed.map((f, i) => (
              <TableRow key={`${f.line}-${f.barcode}-${i}`}>
                <TableCell className="text-right">{f.line || '—'}</TableCell>
                <TableCell className="font-mono text-xs">{f.barcode || '—'}</TableCell>
                <TableCell>{f.reason}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  )
}
