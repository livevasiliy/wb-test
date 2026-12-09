export interface Failure {
  line: number
  barcode: string
  reason: string
}

export interface Issue {
  severity: 'error' | 'warning'
  code: string
  title: string
  message: string
  actions: string[]
  raw?: string
}

export interface CurrentPass {
  started: string
  finished: string
  running: boolean
  source: string
  attempt: number
  updated: number
  total: number
  fileRows: number
  processed: number
  failed: Failure[]
  lastError?: string
  skipped: boolean
  paused: boolean
  nextRun?: string
  fileHash?: string
  issue?: Issue
}

export interface Pass {
  id: number
  started: string
  finished: string
  source: string
  attempts: number
  total: number
  fileRows: number
  updated: number
  fileHash?: string
  failed: Failure[]
  lastError?: string
  skipped?: boolean
}

export interface FileVersion {
  hash: string
  size: number
  modTime: string
  firstSeen: string
  rows: number
  problems: number
}

export interface RequestRecord {
  id: number
  time: string
  method: string
  url: string
  status: number
  durationMs: number
  error?: string
  reqHeaders?: Record<string, string>
  respContentType?: string
  reqBody?: string
  respBody?: string
  truncated?: boolean
}
