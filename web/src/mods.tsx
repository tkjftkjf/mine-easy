import { useState, type FormEvent } from 'react'
import { Search, Trash2 } from 'lucide-react'
import { api, type Project, type Server } from './api'
import { Button } from "@/components/ui/button"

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

  return <section className="panel backup-panel" aria-labelledby="mods-heading">
    <div className="section-heading">
      <div><h2 id="mods-heading">Fabric 모드</h2>
        <p className="muted">Modrinth에서 서버용 모드를 찾아 설치합니다. 고정한 모드는 업데이트되지 않습니다.</p></div>
      <Button variant="outline" disabled={disabled || mods.length === 0} onClick={() => void act(() => api(base + '/update', 'POST'))}>모두 업데이트</Button>
    </div>
    {server.pending && <p className="notice" role="status">모드 변경은 서버 재시작 시 적용됩니다.</p>}
    <form className="mod-search" onSubmit={event => void search(event)}>
      <label className="field"><span>모드 검색</span>
        <input value={query} disabled={disabled} onChange={event => setQuery(event.target.value)} />
      </label>
      <Button type="submit" variant="outline" disabled={disabled}><Search /> 검색</Button>
    </form>
    {searchError && <p className="notice error" role="alert">{searchError}</p>}
    {results && (results.length === 0 ? <p className="muted">검색 결과가 없습니다.</p> : <ul className="backup-list">
      {results.map(project => <li key={project.id} className="backup-row">
        <div className="backup-label"><strong>{project.title}</strong><span className="muted">{project.description}</span></div>
        <Button variant="outline" disabled={disabled || installed.has(project.id)}
          onClick={() => void act(() => api(base, 'POST', { projectId: project.id }))}>
          {installed.has(project.id) ? '설치됨' : '설치'}
        </Button>
      </li>)}
    </ul>)}
    {mods.length === 0 ? <p className="backup-empty muted">설치된 모드가 없습니다.</p> : <ul className="backup-list">
      {mods.map(mod => <li key={mod.projectId} className="backup-row">
        <div className="backup-label">
          <strong>{mod.title}</strong>
          <span className="muted">{mod.versionNumber}</span>
          <span className="badge">{mod.pinned ? '고정됨' : '자동 업데이트'}</span>
        </div>
        <div className="actions">
          <Button variant="outline" disabled={disabled}
            onClick={() => void act(() => api(base + '/' + encodeURIComponent(mod.projectId) + '/pin', 'PUT', { pinned: !mod.pinned }))}>
            {mod.pinned ? '고정 해제' : '버전 고정'}
          </Button>
          <Button variant="destructive" disabled={disabled}
            onClick={() => void act(() => api(base + '/' + encodeURIComponent(mod.projectId), 'DELETE'))}><Trash2 /> 삭제</Button>
        </div>
      </li>)}
    </ul>}
  </section>
}
