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
  processed: number
  failed: Failure[]
  lastError?: string
  skipped: boolean
  issue?: Issue
}

export interface Pass {
  id: number
  started: string
  finished: string
  source: string
  attempts: number
  total: number
  updated: number
  fileHash?: string
  failed: Failure[]
  lastError?: string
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
  time: string
  method: string
  url: string
  status: number
  durationMs: number
  error?: string
  reqBody?: string
  respBody?: string
  truncated?: boolean
}
