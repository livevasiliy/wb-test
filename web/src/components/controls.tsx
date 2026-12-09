import { useEffect, useState } from 'react'
import { Pause, Play, RefreshCw } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import type { CurrentPass } from '@/types'

interface Reply {
  ok: boolean
  data: { message?: string }
}

async function send(url: string): Promise<Reply> {
  const res = await fetch(url, { method: 'POST', headers: { 'X-Requested-With': 'wbsync' } })
  const data = await res.json().catch(() => ({}))
  return { ok: res.ok, data }
}

// NextRunCountdown shows how long until the next request or pass starts.
export function NextRunCountdown({ nextRun, paused, running }: { nextRun?: string; paused: boolean; running: boolean }) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(id)
  }, [])

  // The current pass state has its own badge (PassStatus); here only the countdown.
  let text: string
  if (running || paused || !nextRun) return null
  else {
    const left = Math.max(0, Math.ceil((Date.parse(nextRun) - now) / 1000))
    const m = Math.floor(left / 60)
    const s = String(left % 60).padStart(2, '0')
    text = `Запуск: через ${m}:${s}`
  }
  return <span className="text-sm tabular-nums text-muted-foreground">{text}</span>
}

// PassStatus shows the state of the current pass: paused, running, skipped, failed or done.
export function PassStatus({ current }: { current?: CurrentPass }) {
  if (!current) return null
  let label: string
  let variant: 'default' | 'secondary' | 'destructive' = 'secondary'
  if (current.paused) label = 'на паузе'
  else if (current.running) {
    label = `идёт, попытка ${current.attempt}`
    variant = 'default'
  } else if (current.skipped) label = 'пропущен'
  else if (current.issue) {
    label = 'ошибка'
    variant = 'destructive'
  } else label = 'завершён'
  return <Badge variant={variant}>Проход: {label}</Badge>
}

// HeaderControls is the row of icon buttons: pause/resume and run now.
export function HeaderControls({ paused, running }: { paused: boolean; running: boolean }) {
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState<string | null>(null)

  const act = async (url: string) => {
    setBusy(true)
    setNote(null)
    try {
      const r = await send(url)
      setNote(r.data.message ?? (r.ok ? 'Готово.' : 'Не удалось выполнить действие.'))
    } catch (e) {
      setNote(`Нет связи с сервисом: ${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setBusy(false)
    }
  }

  const pauseLabel = paused ? 'Продолжить' : 'Пауза'
  return (
    <div className="flex items-center gap-1">
      {note && (
        <span role="status" aria-live="polite" className="max-w-xs truncate text-sm text-muted-foreground" title={note}>
          {note}
        </span>
      )}
      <Button
        size="icon"
        variant="outline"
        className="size-11 sm:size-8"
        aria-label={pauseLabel}
        title={pauseLabel}
        disabled={busy}
        onClick={() => act(paused ? '/api/resume' : '/api/pause')}
      >
        {paused ? <Play /> : <Pause />}
      </Button>
      <Button
        size="icon"
        variant="outline"
        className="size-11 sm:size-8"
        aria-label="Проверить сейчас"
        title="Проверить сейчас"
        disabled={busy || running || paused}
        onClick={() => act('/api/pass/run')}
      >
        <RefreshCw />
      </Button>
    </div>
  )
}
