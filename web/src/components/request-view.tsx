import type { ReactNode } from 'react'
import { Badge } from '@/components/ui/badge'
import type { RequestRecord } from '@/types'

// Tokens of pretty-printed JSON: strings, keys (string followed by a colon), numbers, booleans and null.
const TOKEN = /("(?:\\.|[^"\\])*")(\s*:)?|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g

function highlight(src: string): ReactNode[] {
  const out: ReactNode[] = []
  let last = 0
  let key = 0
  for (const m of src.matchAll(TOKEN)) {
    const start = m.index ?? 0
    if (start > last) out.push(src.slice(last, start))
    const tok = m[0]
    let cls = 'text-amber-700 dark:text-amber-400' // numbers
    if (m[1] !== undefined) {
      cls = m[2] ? 'text-sky-700 dark:text-sky-400' : 'text-emerald-700 dark:text-emerald-400'
    } else if (tok === 'true' || tok === 'false' || tok === 'null') {
      cls = 'text-violet-700 dark:text-violet-400'
    }
    out.push(
      <span key={key++} className={cls}>
        {m[1] !== undefined ? m[1] : tok}
      </span>,
    )
    if (m[2]) out.push(m[2])
    last = start + tok.length
  }
  if (last < src.length) out.push(src.slice(last))
  return out
}

// prettyLenient indents JSON without parsing it, so a body cut by the history
// limit is still readable. Whitespace outside strings is replaced by layout.
function prettyLenient(src: string): string {
  let out = ''
  let depth = 0
  let inStr = false
  let esc = false
  const pad = () => '  '.repeat(depth)
  for (let i = 0; i < src.length; i++) {
    const c = src[i]
    if (inStr) {
      out += c
      if (esc) esc = false
      else if (c === '\\') esc = true
      else if (c === '"') inStr = false
      continue
    }
    if (c === '"') {
      inStr = true
      out += c
    } else if (c === '{' || c === '[') {
      const close = c === '{' ? '}' : ']'
      if (src[i + 1] === close) {
        out += c + close
        i++
      } else {
        depth++
        out += c + '\n' + pad()
      }
    } else if (c === '}' || c === ']') {
      depth = Math.max(0, depth - 1)
      out += '\n' + pad() + c
    } else if (c === ',') {
      out += ',\n' + pad()
    } else if (c === ':') {
      out += ': '
    } else if (!/\s/.test(c)) {
      out += c
    }
  }
  return out
}

// formatJson returns the body indented, or null when it is not JSON-like text.
function formatJson(text: string): string | null {
  const t = text.trim()
  if (!t.startsWith('{') && !t.startsWith('[')) return null
  try {
    return JSON.stringify(JSON.parse(t), null, 2)
  } catch {
    return prettyLenient(t)
  }
}

// JsonBlock pretty-prints a JSON body with syntax colours. Text that is not JSON
// is shown as it is.
export function JsonBlock({ text }: { text?: string }) {
  if (!text) return <pre className="rounded-md bg-muted p-2 text-muted-foreground">—</pre>
  const pretty = formatJson(text)
  if (pretty === null) {
    return <pre className="max-h-64 overflow-auto rounded-md bg-muted p-2 whitespace-pre-wrap break-all">{text}</pre>
  }
  return <pre className="max-h-64 overflow-auto rounded-md bg-muted p-2 whitespace-pre">{highlight(pretty)}</pre>
}

// MethodBadge shows the request type: GET is quiet, DELETE is a warning, writes are emphasised.
export function MethodBadge({ method }: { method: string }) {
  const variant = method === 'GET' ? 'secondary' : method === 'DELETE' ? 'destructive' : 'default'
  return <Badge variant={variant}>{method}</Badge>
}

// ContentTypeBadge shows the response type in a short form.
export function ContentTypeBadge({ value }: { value?: string }) {
  if (!value) return <Badge variant="secondary">—</Badge>
  const v = value.toLowerCase()
  const label = v.includes('json') ? 'JSON' : v.includes('html') ? 'HTML' : v.includes('text') ? 'текст' : value.split(';')[0]
  return (
    <Badge variant="secondary" title={value}>
      {label}
    </Badge>
  )
}

// downloadRecord saves the full log of one request as a JSON file. The list only
// holds clipped bodies, so the full record is requested from the server.
export async function downloadRecord(r: RequestRecord) {
  let body: string
  try {
    const res = await fetch(`/api/requests/${r.id}/log`)
    if (!res.ok) throw new Error(`HTTP ${res.status}`)
    body = JSON.stringify(await res.json(), null, 2)
  } catch (e) {
    window.alert(`Не удалось получить полный лог, скачан короткий вариант: ${e instanceof Error ? e.message : String(e)}`)
    body = JSON.stringify(r, null, 2)
  }
  const url = URL.createObjectURL(new Blob([body], { type: 'application/json' }))
  const stamp = r.time.replace(/[:.]/g, '-')
  const a = document.createElement('a')
  a.href = url
  a.download = `wb-request-${stamp}-${r.method}.json`
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}
