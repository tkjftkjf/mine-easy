import { useState } from 'react'
import { Check, Copy, Play, RotateCw, Square } from 'lucide-react'
import type { Server } from './api'
import type { Action } from './app'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export const dateFormat = new Intl.DateTimeFormat('ko-KR', { dateStyle: 'medium', timeStyle: 'short' })
const deletionSteps: [RegExp, string][] = [
  [/^waiting for pod \S+ to stop$/, 'Pod 종료 대기'],
  [/^waiting for StatefulSet \S+ to be deleted$/, 'StatefulSet 삭제 대기'],
  [/^waiting for Service \S+ to be deleted$/, 'Service 삭제 대기'],
  [/^waiting for volume \S+-world to be released$/, '월드 볼륨 해제 대기'],
  [/^waiting for volume \S+-backup to be released$/, '백업 볼륨 해제 대기'],
  [/^waiting for Secret \S+ to be deleted$/, 'RCON Secret 삭제 대기'],
]

/** Korean label for the API's English deletion step; other API errors pass through unchanged. */
export function deletionStep(error: string) {
  return deletionSteps.find(([pattern]) => pattern.test(error))?.[1] ?? error
}

export const statuses = { Running: '실행 중', Starting: '시작 중', Disabled: '중지됨', Failed: '실패', Maintenance: '작업 중', Deleting: '삭제 중' }
const operations = { backup: '백업 중', restore: '복원 중', delete: '백업 삭제 중', apply: '변경 적용 중' }
const tones = {
  Running: 'bg-success/15 text-success',
  Starting: 'bg-warning/15 text-warning',
  Disabled: 'bg-muted text-muted-foreground',
  Failed: 'bg-destructive/15 text-destructive',
  Maintenance: 'bg-warning/15 text-warning',
  Deleting: 'bg-destructive/15 text-destructive',
}

export function Brand() {
  return <span className="inline-flex items-center gap-2 text-base font-extrabold tracking-tight whitespace-nowrap">
    <svg viewBox="0 0 40 40" className="size-7 shrink-0" aria-hidden="true">
      <path fill="#83a95d" d="M20 3 36 12 20 21 4 12Z" />
      <path fill="#996747" d="M4 12 20 21 20 38 4 29Z" />
      <path fill="#765139" d="M36 12 20 21 20 38 36 29Z" />
      <path fill="#577b42" d="m4 12 16 9v6l-5-3v2l-5-3v-2l-6-3Z" />
      <path fill="#3f6240" d="m36 12-16 9v6l5-3v2l5-3v-2l6-3Z" />
      <path fill="#afc981" d="m20 7 5 3-5 3-5-3Z" />
    </svg>
    Mine Easy
  </span>
}

export function StatusDot({ status, className }: { status: Server['status']; className?: string }) {
  return <span aria-hidden="true" className={cn('size-2 shrink-0 rounded-full bg-current', tones[status].split(' ')[1], className)} />
}

export function StatusBadge({ status, operation }: Pick<Server, 'status' | 'operation'>) {
  return <Badge className={tones[status]}><StatusDot status={status} />{status === 'Maintenance' && operation ? operations[operation] : statuses[status]}</Badge>
}

export function Address({ address }: { address: string }) {
  const [copyState, setCopyState] = useState('')
  async function copy() {
    try {
      await navigator.clipboard.writeText(address)
      setCopyState('복사됨')
    } catch {
      setCopyState('복사 실패')
    }
  }
  return <div className="flex min-w-0 items-center gap-1">
    <code className="truncate font-mono text-xs text-muted-foreground">{address}</code>
    <Button variant="ghost" size="icon-sm" aria-label="접속 주소 복사" title="접속 주소 복사" onClick={() => void copy()}>
      {copyState === '복사됨' ? <Check /> : <Copy />}
    </Button>
    <span className="text-xs text-success" role="status">{copyState}</span>
  </div>
}

export function Power({ server, busy, action, restart }: { server: Server; busy: boolean; action: (action: Action) => void; restart?: boolean }) {
  if (server.status === 'Disabled') return <Button disabled={busy} onClick={() => action('start')}><Play /> {server.pending ? '변경 적용 후 시작' : '시작'}</Button>
  if (server.status !== 'Running' && server.status !== 'Starting') return null
  return <>
    {restart && server.status === 'Running' && <Button variant="outline" disabled={busy} onClick={() => action('restart')}>
      <RotateCw /> {server.pending ? '변경 적용 후 재시작' : '재시작'}
    </Button>}
    <Button variant="outline" disabled={busy} onClick={() => action('stop')}><Square /> 중지</Button>
  </>
}
