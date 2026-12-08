import { Fragment, useState } from 'react'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { fmtBytes, fmtTime, shortHash, sourceLabel } from '@/lib/format'
import { usePoll } from '@/lib/api'
import type { CurrentPass, FileVersion, Failure, Issue, Pass, RequestRecord } from '@/types'

interface StatusResp { current: CurrentPass }
interface ListResp<T> { items: T[] }

export default function App() {
  const status = usePoll<StatusResp>('/api/status', 1000)
  const passes = usePoll<ListResp<Pass>>('/api/passes?limit=50', 2000)
  const requests = usePoll<ListResp<RequestRecord>>('/api/requests?limit=200', 2000)
  const files = usePoll<ListResp<FileVersion>>('/api/files?limit=50', 2000)

  const current = status.data?.current
  const failedRows = (passes.data?.items ?? []).flatMap((p) =>
    p.failed.map((f) => ({ passId: p.id, passFinished: p.finished, ...f })),
  )

  return (
    <div className="mx-auto max-w-6xl space-y-6 p-4 md:p-8">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Остатки Wildberries</h1>
          <p className="text-sm text-muted-foreground">Синхронизация stocks.csv с WB (FBS)</p>
        </div>
        {status.error && <Badge variant="destructive">API недоступен: {status.error}</Badge>}
      </header>

      <CurrentCard current={current} />

      <Tabs defaultValue="passes">
        <TabsList className="flex-wrap">
          <TabsTrigger value="passes">Проходы</TabsTrigger>
          <TabsTrigger value="failed">Не загружено</TabsTrigger>
          <TabsTrigger value="files">Файл</TabsTrigger>
          <TabsTrigger value="requests">Запросы</TabsTrigger>
        </TabsList>

        <TabsContent value="passes">
          <Card>
            <CardHeader>
              <CardTitle>История проходов</CardTitle>
              <CardDescription>Новые сверху. Учитываются только завершённые проходы.</CardDescription>
            </CardHeader>
            <CardContent className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>№</TableHead>
                    <TableHead>Завершён</TableHead>
                    <TableHead>Источник</TableHead>
                    <TableHead className="text-right">Позиций</TableHead>
                    <TableHead className="text-right">Обновлено</TableHead>
                    <TableHead className="text-right">Не прошло</TableHead>
                    <TableHead>Файл (sha256)</TableHead>
                    <TableHead className="text-right">Попыток</TableHead>
                    <TableHead>Результат</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(passes.data?.items ?? []).map((p) => (
                    <TableRow key={p.id}>
                      <TableCell>{p.id}</TableCell>
                      <TableCell>{fmtTime(p.finished)}</TableCell>
                      <TableCell>{sourceLabel(p.source)}</TableCell>
                      <TableCell className="text-right">{p.total}</TableCell>
                      <TableCell className="text-right">{p.updated}</TableCell>
                      <TableCell className="text-right">
                        <Badge variant={p.failed.length ? 'destructive' : 'secondary'}>{p.failed.length}</Badge>
                      </TableCell>
                      <TableCell className="font-mono text-xs">{shortHash(p.fileHash)}</TableCell>
                      <TableCell className="text-right">{p.attempts}</TableCell>
                      <TableCell className="max-w-[360px]">
                        {p.lastError ? (
                          <Badge variant="destructive" title={p.lastError} className="max-w-full truncate">
                            ошибка: {p.lastError}
                          </Badge>
                        ) : (
                          <Badge variant="secondary">успешно</Badge>
                        )}
                      </TableCell>
                    </TableRow>
                  ))}
                  {!passes.data?.items?.length && <EmptyRow cols={9} text="Проходов пока нет" />}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="failed">
          <Card>
            <CardHeader>
              <CardTitle>Строки, которые не загружены</CardTitle>
              <CardDescription>
                Номер строки в stocks.csv, баркод и причина. Новые сверху, по всем проходам.
              </CardDescription>
            </CardHeader>
            <CardContent className="overflow-x-auto">
              <FailedTable rows={failedRows} />
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="files">
          <Card>
            <CardHeader>
              <CardTitle>История файла stocks.csv</CardTitle>
              <CardDescription>Запись появляется при каждом новом содержимом файла.</CardDescription>
            </CardHeader>
            <CardContent className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Впервые замечен</TableHead>
                    <TableHead>Изменён</TableHead>
                    <TableHead className="text-right">Размер</TableHead>
                    <TableHead className="text-right">Строк</TableHead>
                    <TableHead className="text-right">С ошибками</TableHead>
                    <TableHead>sha256</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(files.data?.items ?? []).map((f) => (
                    <TableRow key={f.hash + f.firstSeen}>
                      <TableCell>{fmtTime(f.firstSeen)}</TableCell>
                      <TableCell>{fmtTime(f.modTime)}</TableCell>
                      <TableCell className="text-right">{fmtBytes(f.size)}</TableCell>
                      <TableCell className="text-right">{f.rows}</TableCell>
                      <TableCell className="text-right">{f.problems}</TableCell>
                      <TableCell className="font-mono text-xs">{shortHash(f.hash)}</TableCell>
                    </TableRow>
                  ))}
                  {!files.data?.items?.length && <EmptyRow cols={6} text="Файл ещё не читался" />}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="requests">
          <Card>
            <CardHeader>
              <CardTitle>История запросов к WB</CardTitle>
              <CardDescription>Последние 200 запросов. Нажмите строку, чтобы увидеть тела запроса и ответа.</CardDescription>
            </CardHeader>
            <CardContent className="overflow-x-auto">
              <RequestsTable items={requests.data?.items ?? []} />
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>
    </div>
  )
}

function CurrentCard({ current }: { current?: CurrentPass }) {
  if (!current) {
    return (
      <Card>
        <CardContent className="pt-6 text-sm text-muted-foreground">Загрузка состояния…</CardContent>
      </Card>
    )
  }
  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between space-y-0">
        <CardTitle>Текущий проход</CardTitle>
        <Badge variant={current.running ? 'default' : 'secondary'}>
          {current.running
            ? `идёт, попытка ${current.attempt}`
            : current.skipped
              ? 'пропущен'
              : 'завершён'}
        </Badge>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        {current.skipped ? (
          <p className="text-muted-foreground">
            Файл не изменился с последнего успешного прохода, запросы к WB не отправлялись. Позиций в файле: {current.total}.
          </p>
        ) : (
          <>
            <Progress value={progressPercent(current)} aria-label="Прогресс прохода" />
            <p className="text-muted-foreground" data-testid="progress-text">
              Обработано {current.processed} из {current.total} ({progressPercent(current)}%)
            </p>
          </>
        )}
        <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
        <Stat label="Источник" value={sourceLabel(current.source)} />
        <Stat label="Позиций" value={String(current.total)} />
        <Stat label="Обновлено" value={String(current.updated)} />
        <Stat label="Не прошло" value={String(current.failed.length)} />
        <Stat label="Начат" value={fmtTime(current.started)} />
        <Stat label="Завершён" value={fmtTime(current.finished)} />
        </div>
      </CardContent>
      {current.issue && <IssueAlert issue={current.issue} running={current.running} />}
    </Card>
  )
}

const ACTION_LABELS: Record<string, string> = {
  retry_now: 'Повторить сейчас',
  check_access: 'Проверить доступ',
  copy_rps: 'Скопировать REQUESTS_PER_SECOND=0.5',
}

function IssueAlert({ issue, running }: { issue: Issue; running: boolean }) {
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState<string | null>(null)
  const [checkIssue, setCheckIssue] = useState<Issue | null>(null)

  const act = async (action: string) => {
    setNote(null)
    if (action === 'copy_rps') {
      try {
        await navigator.clipboard.writeText('REQUESTS_PER_SECOND=0.5')
        setNote('Скопировано. Вставьте строку в .env и перезапустите сервис: docker compose restart.')
      } catch {
        setNote('Не удалось скопировать. Выставьте REQUESTS_PER_SECOND=0.5 в .env вручную.')
      }
      return
    }
    setBusy(true)
    try {
      if (action === 'retry_now') {
        const res = await fetch('/api/pass/run', { method: 'POST' })
        const body = await res.json()
        setNote(body.message ?? (res.ok ? 'Проход запущен.' : 'Не удалось запустить проход.'))
      } else if (action === 'check_access') {
        const res = await fetch('/api/check-access', { method: 'POST' })
        const body = await res.json()
        if (body.ok) {
          setCheckIssue(null)
          setNote(body.message)
        } else {
          setCheckIssue(body.issue ?? null)
          setNote(null)
        }
      }
    } catch (e) {
      setNote(`Нет связи с сервисом: ${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setBusy(false)
    }
  }

  const shown = checkIssue ?? issue
  return (
    <Alert variant={shown.severity === 'error' ? 'destructive' : 'default'} className="mx-6 mb-6 w-auto">
      <AlertTitle>{shown.title}</AlertTitle>
      <AlertDescription className="space-y-3">
        <p>{shown.message}</p>
        {note && <p className="text-foreground">{note}</p>}
        {shown.actions.length > 0 && (
          <div className="flex flex-wrap gap-2">
            {shown.actions.map((a) => (
              <Button
                key={a}
                size="sm"
                variant={a === 'retry_now' ? 'default' : 'outline'}
                disabled={busy || (a === 'retry_now' && (running || shown.code === 'banned'))}
                onClick={() => act(a)}
              >
                {ACTION_LABELS[a] ?? a}
              </Button>
            ))}
          </div>
        )}
        {shown.raw && (
          <details className="text-xs">
            <summary className="cursor-pointer text-muted-foreground">Технические детали</summary>
            <pre className="mt-2 max-h-40 overflow-auto rounded-md bg-muted p-2 whitespace-pre-wrap break-all">{shown.raw}</pre>
          </details>
        )}
      </AlertDescription>
    </Alert>
  )
}

function progressPercent(p: CurrentPass): number {
  if (!p.total) return p.running ? 0 : 100
  return Math.min(100, Math.round((p.processed / p.total) * 100))
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <p className="text-muted-foreground">{label}</p>
      <p className="font-medium">{value}</p>
    </div>
  )
}

function EmptyRow({ cols, text }: { cols: number; text: string }) {
  return (
    <TableRow>
      <TableCell colSpan={cols} className="text-center text-muted-foreground">
        {text}
      </TableCell>
    </TableRow>
  )
}

function FailedTable({ rows }: { rows: (Failure & { passId: number; passFinished: string })[] }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Проход</TableHead>
          <TableHead>Завершён</TableHead>
          <TableHead className="text-right">Строка</TableHead>
          <TableHead>Баркод</TableHead>
          <TableHead>Причина</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((r, i) => (
          <TableRow key={`${r.passId}-${r.line}-${r.barcode}-${i}`}>
            <TableCell>{r.passId}</TableCell>
            <TableCell>{fmtTime(r.passFinished)}</TableCell>
            <TableCell className="text-right">{r.line || '—'}</TableCell>
            <TableCell className="font-mono text-xs">{r.barcode}</TableCell>
            <TableCell>{r.reason}</TableCell>
          </TableRow>
        ))}
        {!rows.length && <EmptyRow cols={5} text="Непрошедших строк нет" />}
      </TableBody>
    </Table>
  )
}

function RequestsTable({ items }: { items: RequestRecord[] }) {
  const [open, setOpen] = useState<number | null>(null)
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Время</TableHead>
          <TableHead>Метод</TableHead>
          <TableHead>Адрес</TableHead>
          <TableHead>Ответ</TableHead>
          <TableHead className="text-right">мс</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((r, i) => (
          <Fragment key={`${r.time}-${i}`}>
            <TableRow className="cursor-pointer" onClick={() => setOpen(open === i ? null : i)}>
              <TableCell>{fmtTime(r.time)}</TableCell>
              <TableCell>{r.method}</TableCell>
              <TableCell className="max-w-[320px] truncate font-mono text-xs">{r.url}</TableCell>
              <TableCell>
                <StatusBadge status={r.status} error={r.error} />
              </TableCell>
              <TableCell className="text-right">{r.durationMs}</TableCell>
            </TableRow>
            {open === i && (
              <TableRow>
                <TableCell colSpan={5}>
                  <Details record={r} />
                </TableCell>
              </TableRow>
            )}
          </Fragment>
        ))}
        {!items.length && <EmptyRow cols={5} text="Запросов пока нет" />}
      </TableBody>
    </Table>
  )
}

function StatusBadge({ status, error }: { status: number; error?: string }) {
  if (error) return <Badge variant="destructive">ошибка сети</Badge>
  if (status >= 400) return <Badge variant="destructive">{status}</Badge>
  return <Badge variant="secondary">{status}</Badge>
}

function Details({ record }: { record: RequestRecord }) {
  return (
    <div className="space-y-3 text-xs">
      {record.error && <p className="text-destructive">{record.error}</p>}
      <div>
        <p className="mb-1 font-medium">Тело запроса</p>
        <pre className="max-h-64 overflow-auto rounded-md bg-muted p-2 whitespace-pre-wrap break-all">
          {record.reqBody || '—'}
        </pre>
      </div>
      <div>
        <p className="mb-1 font-medium">Тело ответа</p>
        <pre className="max-h-64 overflow-auto rounded-md bg-muted p-2 whitespace-pre-wrap break-all">
          {record.respBody || '—'}
        </pre>
      </div>
      {record.truncated && <p className="text-muted-foreground">Тела обрезаны до 4000 символов. Полный текст в logs/wbsync.log.</p>}
    </div>
  )
}
