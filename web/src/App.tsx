import { useCallback, useMemo, useState } from 'react'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { fmtBytes, fmtTime } from '@/lib/format'
import { usePoll } from '@/lib/api'
import { HeaderControls, NextRunCountdown, PassStatus } from '@/components/controls'
import { FailedDialog } from '@/components/failed-details'
import { FilterBar, Pager, SelectFilter, TextFilter, usePaged } from '@/components/table-tools'
import type { CurrentPass, FileVersion, Pass, RequestRecord } from '@/types'
import { MethodBadge, downloadRecord } from '@/components/request-view'
import { Download } from 'lucide-react'

interface StatusResp { current: CurrentPass }
interface ListResp<T> { items: T[] }

// passResult classifies a pass the same way the result badge does: a skipped pass has no errors, so it is "ok".
function passResult(p: Pass): 'failed' | 'ok' {
  return p.lastError || p.failed.length > 0 ? 'failed' : 'ok'
}

export default function App() {
  const status = usePoll<StatusResp>('/api/status', 1000)
  const passes = usePoll<ListResp<Pass>>('/api/passes?limit=50', 2000)
  const requests = usePoll<ListResp<RequestRecord>>('/api/requests?limit=200', 2000)
  const files = usePoll<ListResp<FileVersion>>('/api/files?limit=50', 2000)
  const [failedPass, setFailedPass] = useState<Pass | null>(null)
  const closeFailed = useCallback(() => setFailedPass(null), [])

  const current = status.data?.current

  return (
    <div className="mx-auto max-w-6xl space-y-6 p-4 md:p-8">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Остатки Wildberries</h1>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          {status.error && <Badge variant="destructive">API недоступен: {status.error}</Badge>}
          <PassStatus current={current} />
          <NextRunCountdown nextRun={current?.nextRun} paused={!!current?.paused} running={!!current?.running} />
          <HeaderControls paused={!!current?.paused} running={!!current?.running} />
        </div>
      </header>

      <FailedDialog pass={failedPass} onClose={closeFailed} />

      <Tabs defaultValue="passes">
        <TabsList className="flex-wrap">
          <TabsTrigger value="passes">Проходы</TabsTrigger>
          <TabsTrigger value="files">Файл</TabsTrigger>
          <TabsTrigger value="requests">Запросы</TabsTrigger>
        </TabsList>

        <TabsContent value="passes">
          <PassesCard items={passes.data?.items ?? []} onShowFailed={setFailedPass} />
        </TabsContent>

        <TabsContent value="files">
          <FilesCard items={files.data?.items ?? []} />
        </TabsContent>

        <TabsContent value="requests">
          <RequestsCard items={requests.data?.items ?? []} />
        </TabsContent>
      </Tabs>
    </div>
  )
}

function PassesCard({ items, onShowFailed }: { items: Pass[]; onShowFailed: (p: Pass) => void }) {
  const [result, setResult] = useState('all')
  const filtered = useMemo(
    () => (result === 'all' ? items : items.filter((p) => passResult(p) === result)),
    [items, result],
  )
  const { slice, page, pages, total, setPage } = usePaged(filtered, `passes:${result}`)

  return (
    <Card>
      <CardHeader>
        <CardTitle>История проходов</CardTitle>
        <CardDescription>Новые сверху. Учитываются только завершённые проходы.</CardDescription>
      </CardHeader>
      <CardContent className="overflow-x-auto">
        <FilterBar>
          <SelectFilter
            label="Результат"
            value={result}
            onChange={setResult}
            options={[
              { value: 'all', label: 'Все' },
              { value: 'ok', label: 'Успешно' },
              { value: 'failed', label: 'С ошибками' },
            ]}
          />
        </FilterBar>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>№</TableHead>
              <TableHead>Начат</TableHead>
              <TableHead>Завершён</TableHead>
              <TableHead className="text-right">Строк в файле</TableHead>
              <TableHead className="text-right">Обновлено</TableHead>
              <TableHead className="text-right">Не прошло</TableHead>
              <TableHead className="text-right">Попыток</TableHead>
              <TableHead>Результат</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {slice.map((p) => (
              <TableRow key={p.id}>
                <TableCell>{p.id}</TableCell>
                <TableCell>{fmtTime(p.started)}</TableCell>
                <TableCell>{fmtTime(p.finished)}</TableCell>
                <TableCell className="text-right">{p.fileRows}</TableCell>
                <TableCell className="text-right">{p.updated}</TableCell>
                <TableCell className="text-right">
                  {p.failed.length ? (
                    <Button
                      variant="link"
                      className="h-auto p-0 font-semibold text-destructive"
                      title="Показать причины"
                      aria-label={`Не прошло строк: ${p.failed.length}, показать причины`}
                      onClick={() => onShowFailed(p)}
                    >
                      {p.failed.length}
                    </Button>
                  ) : (
                    <Badge variant="secondary">0</Badge>
                  )}
                </TableCell>
                <TableCell className="text-right">{p.skipped ? <span className="text-muted-foreground">пропущен</span> : p.attempts}</TableCell>
                <TableCell className="max-w-[360px]">
                  {passResult(p) === 'failed' ? (
                    <Badge variant="destructive" title={p.lastError || `не прошло строк: ${p.failed.length}`}>
                      с ошибками
                    </Badge>
                  ) : (
                    <Badge variant="secondary">успешно</Badge>
                  )}
                </TableCell>
              </TableRow>
            ))}
            {!total && <EmptyRow cols={8} text={items.length ? 'Ничего не найдено по фильтру' : 'Проходов пока нет'} />}
          </TableBody>
        </Table>
        <Pager page={page} pages={pages} total={total} onChange={setPage} />
      </CardContent>
    </Card>
  )
}

function FilesCard({ items }: { items: FileVersion[] }) {
  const [problems, setProblems] = useState('all')
  const filtered = useMemo(
    () => (problems === 'all' ? items : items.filter((f) => f.problems > 0)),
    [items, problems],
  )
  const { slice, page, pages, total, setPage } = usePaged(filtered, `files:${problems}`)

  return (
    <Card>
      <CardHeader>
        <CardTitle>История файла stocks.csv</CardTitle>
        <CardDescription>Запись появляется при каждом новом содержимом файла.</CardDescription>
      </CardHeader>
      <CardContent className="overflow-x-auto">
        <FilterBar>
          <SelectFilter
            label="Проблемы в строках"
            value={problems}
            onChange={setProblems}
            options={[
              { value: 'all', label: 'Все версии' },
              { value: 'yes', label: 'Только с ошибками' },
            ]}
          />
        </FilterBar>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Впервые замечен</TableHead>
              <TableHead>Изменён</TableHead>
              <TableHead className="text-right">Размер</TableHead>
              <TableHead className="text-right">Строк</TableHead>
              <TableHead className="text-right">С ошибками</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {slice.map((f) => (
              <TableRow key={f.hash + f.firstSeen}>
                <TableCell>{fmtTime(f.firstSeen)}</TableCell>
                <TableCell>{fmtTime(f.modTime)}</TableCell>
                <TableCell className="text-right">{fmtBytes(f.size)}</TableCell>
                <TableCell className="text-right">{f.rows}</TableCell>
                <TableCell className="text-right">{f.problems}</TableCell>
              </TableRow>
            ))}
            {!total && <EmptyRow cols={5} text={items.length ? 'Ничего не найдено по фильтру' : 'Файл ещё не читался'} />}
          </TableBody>
        </Table>
        <Pager page={page} pages={pages} total={total} onChange={setPage} />
      </CardContent>
    </Card>
  )
}

function RequestsCard({ items }: { items: RequestRecord[] }) {
  const [method, setMethod] = useState('all')
  const [outcome, setOutcome] = useState('all')
  const [query, setQuery] = useState('')

  const methods = useMemo(() => Array.from(new Set(items.map((r) => r.method))).sort(), [items])
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return items.filter((r) => {
      if (method !== 'all' && r.method !== method) return false
      const failed = !!r.error || r.status >= 400
      if (outcome === 'ok' && failed) return false
      if (outcome === 'failed' && !failed) return false
      if (q && !r.url.toLowerCase().includes(q)) return false
      return true
    })
  }, [items, method, outcome, query])
  const { slice, page, pages, total, setPage } = usePaged(filtered, `requests:${method}:${outcome}:${query}`)

  return (
    <Card>
      <CardHeader>
        <CardTitle>История запросов к WB</CardTitle>
        <CardDescription>Последние 200 запросов. Кнопка в строке скачивает полный лог запроса с телами.</CardDescription>
      </CardHeader>
      <CardContent className="overflow-x-auto">
        <FilterBar>
          <SelectFilter
            label="Метод"
            value={method}
            onChange={setMethod}
            options={[{ value: 'all', label: 'Все' }, ...methods.map((m) => ({ value: m, label: m }))]}
          />
          <SelectFilter
            label="Ответ"
            value={outcome}
            onChange={setOutcome}
            options={[
              { value: 'all', label: 'Все' },
              { value: 'ok', label: 'Успешные' },
              { value: 'failed', label: 'Ошибки' },
            ]}
          />
          <TextFilter label="Адрес" value={query} onChange={setQuery} />
        </FilterBar>
        <RequestsTable items={slice} emptyText={items.length ? 'Ничего не найдено по фильтру' : 'Запросов пока нет'} />
        <Pager page={page} pages={pages} total={total} onChange={setPage} />
      </CardContent>
    </Card>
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

function RequestsTable({ items, emptyText }: { items: RequestRecord[]; emptyText: string }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Время</TableHead>
          <TableHead>Запрос</TableHead>
          <TableHead>Адрес</TableHead>
          <TableHead>Ответ</TableHead>
          <TableHead className="text-right">мс</TableHead>
          <TableHead>
            <span className="sr-only">Скачать</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((r) => (
          <TableRow key={r.id}>
            <TableCell>{fmtTime(r.time)}</TableCell>
            <TableCell>
              <MethodBadge method={r.method} />
            </TableCell>
            <TableCell className="max-w-[320px] truncate font-mono text-xs" title={r.url}>
              {r.url}
            </TableCell>
            <TableCell>
              <StatusBadge status={r.status} error={r.error} />
            </TableCell>
            <TableCell className="text-right">{r.durationMs}</TableCell>
            <TableCell>
              <Button
                size="icon"
                variant="ghost"
                aria-label="Скачать лог запроса"
                title="Скачать лог запроса"
                onClick={() => downloadRecord(r)}
              >
                <Download />
              </Button>
            </TableCell>
          </TableRow>
        ))}
        {!items.length && <EmptyRow cols={6} text={emptyText} />}
      </TableBody>
    </Table>
  )
}

function StatusBadge({ status, error }: { status: number; error?: string }) {
  if (error) return <Badge variant="destructive">ошибка сети</Badge>
  if (status >= 400) return <Badge variant="destructive">{status}</Badge>
  return <Badge variant="secondary">{status}</Badge>
}
