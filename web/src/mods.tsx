import { useState, type FormEvent } from 'react'
import { Pin, PinOff, Plus, RefreshCw, Search, Trash2 } from 'lucide-react'
import { api, type Project, type Server } from './api'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'

export function Mods({ server, busy, editable, run }: {
  server: Server
  busy: boolean
  editable: boolean
  run: (work: () => Promise<void>) => Promise<void>
}) {
  const base = 'servers/' + encodeURIComponent(server.id) + '/mods'
  const mods = (server.pending ?? server.config).mods ?? []
  const installed = new Set(mods.map(mod => mod.projectId))
  const [query, setQuery] = useState('')
  const [results, setResults] = useState<Project[]>()
  const [searchError, setSearchError] = useState('')
  const disabled = busy || !editable

  async function search(event: FormEvent) {
    event.preventDefault()
    setSearchError('')
    try {
      setResults(await api<Project[]>(base + '/search?q=' + encodeURIComponent(query)))
    } catch (failure) {
      setSearchError(failure instanceof Error ? failure.message : '모드를 검색할 수 없습니다.')
    }
  }

  const act = (work: () => Promise<unknown>) => run(async () => { await work() })

  return <>
    {server.pending && <Alert role="status"><AlertDescription>모드 변경은 서버를 재시작할 때 적용됩니다.</AlertDescription></Alert>}
    <Card>
      <CardHeader>
        <CardTitle><h2>모드 찾기</h2></CardTitle>
        <CardDescription>Modrinth에서 서버용 Fabric 모드를 찾아 설치합니다. 필요한 의존 모드도 함께 설치됩니다.</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        <form role="search" className="flex gap-2" onSubmit={event => void search(event)}>
          <Input aria-label="모드 검색" placeholder="예: lithium" value={query} disabled={disabled} onChange={event => setQuery(event.target.value)} />
          <Button type="submit" variant="outline" disabled={disabled}><Search /> 검색</Button>
        </form>
        {searchError && <Alert variant="destructive" role="alert"><AlertDescription>{searchError}</AlertDescription></Alert>}
        {results && (results.length === 0 ? <p className="text-sm text-muted-foreground">검색 결과가 없습니다.</p> : <ul className="divide-y border-y">
          {results.map(project => <li key={project.id} className="flex items-center justify-between gap-3 py-2">
            <div className="min-w-0 text-sm">
              <p className="font-medium">{project.title}</p>
              <p className="line-clamp-2 text-muted-foreground">{project.description}</p>
            </div>
            <Button variant="outline" size="sm" disabled={disabled || installed.has(project.id)}
              onClick={() => void act(() => api(base, 'POST', { projectId: project.id }))}>
              {installed.has(project.id) ? '설치됨' : <><Plus /> 설치</>}
            </Button>
          </li>)}
        </ul>)}
      </CardContent>
    </Card>
    <Card>
      <CardHeader>
        <CardTitle><h2>설치된 모드 <span className="text-muted-foreground">{mods.length}</span></h2></CardTitle>
        <CardDescription>고정한 모드는 업데이트되지 않습니다.</CardDescription>
        <CardAction>
          <Button variant="outline" size="sm" disabled={disabled || mods.length === 0} onClick={() => void act(() => api(base + '/update', 'POST'))}><RefreshCw /> 모두 업데이트</Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        {mods.length === 0 ? <p className="rounded-md border border-dashed p-6 text-center text-sm text-muted-foreground">설치된 모드가 없습니다.</p> : <ul className="divide-y border-y">
          {mods.map(mod => <li key={mod.projectId} className="flex flex-wrap items-center justify-between gap-2 py-2">
            <div className="flex min-w-0 flex-wrap items-center gap-2 text-sm">
              <span className="font-medium">{mod.title}</span>
              <code className="font-mono text-xs text-muted-foreground">{mod.versionNumber}</code>
              {mod.pinned && <Badge variant="secondary"><Pin /> 고정됨</Badge>}
            </div>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" disabled={disabled}
                onClick={() => void act(() => api(base + '/' + encodeURIComponent(mod.projectId) + '/pin', 'PUT', { pinned: !mod.pinned }))}>
                {mod.pinned ? <><PinOff /> 고정 해제</> : <><Pin /> 버전 고정</>}
              </Button>
              <Button variant="destructive" size="sm" disabled={disabled}
                onClick={() => void act(() => api(base + '/' + encodeURIComponent(mod.projectId), 'DELETE'))}><Trash2 /> 삭제</Button>
            </div>
          </li>)}
        </ul>}
      </CardContent>
    </Card>
  </>
}
