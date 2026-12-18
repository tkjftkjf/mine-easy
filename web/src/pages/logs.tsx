import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useParams } from '@tanstack/react-router'
import { ArrowDown } from 'lucide-react'
import { message, useApp } from '../app'
import { StatusBadge } from '../common'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { cn } from '@/lib/utils'

const lineCounts = ['100', '500', '1000', '5000']
// Bounds memory on long follow sessions; the API's largest tail is 5000 lines.
const keepLines = 10000

function tone(line: string) {
  // The log view is always dark, so these use fixed light tints instead of theme tokens.
  if (/\b(ERROR|FATAL|SEVERE)\b|Exception/.test(line)) return 'text-red-400'
  if (/\bWARN(ING)?\b/.test(line)) return 'text-amber-300'
  return undefined
}

export function LogsPage() {
  const { id } = useParams({ from: '/servers/$id/logs' })
  const { servers, expire } = useApp()
  const server = servers?.find(item => item.id === id)
  const [tailLines, setTailLines] = useState('500')
  const [previous, setPrevious] = useState(false)
  const [query, setQuery] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const [error, setError] = useState('')
  const [live, setLive] = useState(false)
  const [stick, setStick] = useState(true)
  const view = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const abort = new AbortController()
    let retry: number | undefined
    const follow = !previous

    async function connect() {
      setLines([])
      setError('')
      let delay = 1000
      try {
        const params = new URLSearchParams({ tailLines, follow: String(follow), previous: String(previous) })
        const response = await fetch('/api/servers/' + encodeURIComponent(id) + '/logs?' + params, { credentials: 'same-origin', signal: abort.signal })
        if (response.status === 401) return expire()
        if (!response.ok) {
          const body = await response.json().catch(() => undefined)
          throw new Error(body?.error || '로그를 불러올 수 없습니다.')
        }
        setLive(follow)
        const reader = response.body!.pipeThrough(new TextDecoderStream()).getReader()
        let partial = ''
        for (;;) {
          const { done, value } = await reader.read()
          if (done) break
          const parts = (partial + value).split('\n')
          partial = parts.pop()!
          if (parts.length) setLines(current => current.concat(parts).slice(-keepLines))
        }
        if (partial) setLines(current => current.concat(partial).slice(-keepLines))
      } catch (failure) {
        if (abort.signal.aborted) return
        setError(message(failure))
        delay = 5000
      }
      setLive(false)
      // The API closes follow streams after its write timeout, and stopped servers return an error; reconnect either way.
      if (follow && !abort.signal.aborted) retry = window.setTimeout(() => void connect(), delay)
    }

    void connect()
    return () => {
      abort.abort()
      window.clearTimeout(retry)
    }
  }, [id, tailLines, previous, expire])

  const shown = query ? lines.filter(line => line.toLowerCase().includes(query.toLowerCase())) : lines

  useLayoutEffect(() => {
    if (stick && view.current) view.current.scrollTop = view.current.scrollHeight
  }, [shown, stick])

  if (!server) return <p role="status" className="text-muted-foreground">{servers ? '서버를 찾을 수 없습니다.' : '서버 정보를 불러오는 중…'}</p>

  return <>
    <header className="flex flex-wrap items-center gap-2">
      <h1 tabIndex={-1} className="truncate text-2xl font-bold tracking-tight outline-none">{server.config.name} 로그</h1>
      <StatusBadge status={server.status} operation={server.operation} />
      <span className={cn('text-xs', live ? 'text-success' : 'text-muted-foreground')} role="status">
        {previous ? '크래시 직전 컨테이너' : live ? '● 실시간' : error ? '재연결 대기 중' : '연결 중…'}
      </span>
    </header>
    <div className="flex flex-wrap items-end gap-3">
      <div className="grid gap-2">
        <Label htmlFor="log-lines">줄 수</Label>
        <Select value={tailLines} onValueChange={setTailLines}>
          <SelectTrigger id="log-lines" className="w-28"><SelectValue /></SelectTrigger>
          <SelectContent>{lineCounts.map(count => <SelectItem key={count} value={count}>{count}줄</SelectItem>)}</SelectContent>
        </Select>
      </div>
      <div className="flex h-9 items-center gap-2">
        <Switch id="log-previous" checked={previous} onCheckedChange={setPrevious} />
        <Label htmlFor="log-previous">크래시 직전 로그</Label>
      </div>
      <div className="grid min-w-48 flex-1 gap-2">
        <Label htmlFor="log-search">검색</Label>
        <Input id="log-search" type="search" placeholder="이 단어가 들어간 줄만 보기" value={query} onChange={event => setQuery(event.target.value)} />
      </div>
    </div>
    {error && <Alert variant="destructive" role="alert"><AlertDescription>{error}{!previous && ' 잠시 후 다시 연결합니다.'}</AlertDescription></Alert>}
    <div className="relative">
      <div ref={view} tabIndex={0} aria-label="서버 로그" role="log" aria-live="off"
        onScroll={event => {
          const target = event.currentTarget
          setStick(target.scrollHeight - target.scrollTop - target.clientHeight < 24)
        }}
        className="h-[calc(100dvh-16rem)] min-h-64 overflow-auto rounded-md border bg-sidebar p-3 font-mono text-xs leading-5 text-sidebar-foreground">
        {shown.length === 0 ? <p className="text-sidebar-foreground/60">{query ? '검색 결과가 없습니다.' : '표시할 로그가 없습니다.'}</p> :
          shown.map((line, index) => <div key={index} className={cn('break-all whitespace-pre-wrap', tone(line))}>{line || ' '}</div>)}
      </div>
      {!stick && <Button size="sm" className="absolute right-4 bottom-4" onClick={() => setStick(true)}><ArrowDown /> 최신으로</Button>}
    </div>
  </>
}
