import { useCallback, useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ArrowLeft, ArrowRight, Box, Check, ChevronRight, Copy, LogOut, Play, Plus, RotateCw, Server as ServerIcon, Square, Trash2, TriangleAlert } from 'lucide-react'
import { api, ApiError, type Config, type Server, type Session } from './api'
import { Mods } from './mods'
import { Backups } from './backups'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { displayValue, groups, Settings } from './settings'
import './style.css'

const statuses = { Running: '실행 중', Starting: '시작 중', Disabled: '중지됨', Failed: '실패' }
type Action = 'start' | 'stop' | 'restart' | 'cancel'
type Route = { page: 'list' } | { page: 'create' } | { page: 'detail'; id: string }

function Brand() {
  return <span className="brand">
    <svg viewBox="0 0 40 40" width="34" height="34" aria-hidden="true">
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

function Badge({ status }: { status: Server['status'] }) {
  return <span className={'badge ' + status}><span />{statuses[status]}</span>
}

function Address({ address }: { address: string }) {
  const [copyState, setCopyState] = useState('')
  async function copy() {
    try {
      await navigator.clipboard.writeText(address)
      setCopyState('복사됨')
    } catch {
      setCopyState('복사 실패')
    }
  }
  return <div className="address">
    <code>{address}</code>
    <Button variant="ghost" size="icon" aria-label="접속 주소 복사" title="접속 주소 복사" onClick={copy}>
      {copyState === '복사됨' ? <Check /> : <Copy />}
    </Button>
    <span className="copy-result" role="status">{copyState}</span>
  </div>
}

function Login({ login, busy }: { login: (password: string) => void; busy: boolean }) {
  const [password, setPassword] = useState('')
  return <section className="panel login">
    <div className="tile"><Box /></div>
    <h1>관리자 로그인</h1>
    <p className="muted">서버를 관리하려면 관리자 비밀번호를 입력하세요.</p>
    <form onSubmit={event => { event.preventDefault(); login(password) }}>
      <label className="field">비밀번호
        <input type="password" autoComplete="current-password" required value={password} onChange={event => setPassword(event.target.value)} />
      </label>
      <Button type="submit" disabled={busy}>{busy ? '로그인 중…' : '로그인'} <ArrowRight /></Button>
    </form>
  </section>
}

function Power({ server, busy, action }: { server: Server; busy: boolean; action: (action: Action) => void }) {
  if (server.status === 'Disabled') return <Button variant="outline" disabled={busy} onClick={() => action('start')}><Play /> {server.pending ? '백업 후 시작' : '시작'}</Button>
  if (server.status === 'Running' || server.status === 'Starting') {
    return <Button variant="outline" disabled={busy} onClick={() => action('stop')}><Square /> 중지</Button>
  }
  return null
}

function ServerList({ servers, domain, busy, failed, create, detail, action }: {
  servers: Server[] | null; domain: string; busy: boolean; failed: boolean; create: () => void
  detail: (id: string) => void; action: (id: string, action: Action) => void
}) {
  return <>
    <div className="page-heading">
      <div><h1>서버 {servers && <span className="count">{servers.length}</span>}</h1>
        <p className="muted">Minecraft 서버를 만들고 관리하세요.</p></div>
      <Button disabled={busy} onClick={create}><Plus /> 새 서버</Button>
    </div>
    {servers === null ? !failed && <p role="status">서버 목록을 불러오는 중…</p> : servers.length === 0 ?
      <section className="panel empty">
        <div className="tile"><ServerIcon /></div>
        <h2>첫 서버를 만들어 보세요</h2>
        <p className="muted">서버 이름과 접속 주소를 정한 뒤 새 월드를 시작할 수 있습니다.</p>
        <Button disabled={busy} onClick={create}><Plus /> 새 서버</Button>
      </section> : <ul className="server-list">
      {servers.map(server => <li className="panel server-card" key={server.id}>
        <div className="server-info">
          <div className="tile"><ServerIcon /></div>
          <div className="server-text">
            <div className="server-title"><h2>{server.config.name}</h2><Badge status={server.status} /></div>
            <p className="muted">{server.config.type === 'FABRIC' ? 'Fabric' : 'Vanilla'} · {server.config.version}</p>
            <Address address={hostname(server.config, domain)} />
            {server.error && <p className="server-error">{server.error}</p>}
          </div>
        </div>
        <div className="actions">
          <Power server={server} busy={busy} action={value => action(server.id, value)} />
          <Button variant="ghost" onClick={() => detail(server.id)}>상세 <ChevronRight /></Button>
        </div>
      </li>)}
    </ul>}
  </>
}

function hostname(config: Config, domain: string) {
  return domain ? config.subdomain + '.' + domain : config.subdomain
}

function Back({ onClick }: { onClick: () => void }) {
  return <Button variant="ghost" className="back" onClick={onClick}><ArrowLeft /> 서버 목록</Button>
}

function CreateServer({ defaults, domain, busy, back, save }: {
  defaults: Config; domain: string; busy: boolean; back: () => void; save: (config: Config) => void
}) {
  const [step, setStep] = useState(0)
  const [config, setConfig] = useState(defaults)
  return <>
    <Back onClick={back} />
    <div className="page-heading"><div><h1 tabIndex={-1}>새 서버</h1><p className="muted">기본 설정부터 게임과 리소스 설정까지 순서대로 입력하세요.</p></div></div>
    <ol className="steps" aria-label="서버 생성 단계">
      {groups.map((group, index) => <li key={group.title} aria-current={index === step ? 'step' : undefined}>
        <span>{index < step ? <Check /> : index + 1}</span>{group.title}
      </li>)}
    </ol>
    <form onSubmit={event => {
      event.preventDefault()
      if (step < groups.length - 1) setStep(step + 1)
      else save(config)
    }}>
      <Settings index={step} config={config} domain={domain} disabled={busy}
        update={(key, value) => setConfig(current => ({ ...current, [key]: value }))} />
      <div className="form-actions">
        <Button variant="outline" disabled={busy} onClick={() => step === 0 ? back() : setStep(step - 1)}>{step === 0 ? '취소' : '이전'}</Button>
        <Button type="submit" disabled={busy}>{busy ? '생성 중…' : step === groups.length - 1 ? '서버 만들기' : '다음'} <ArrowRight /></Button>
      </div>
    </form>
  </>
}

function DeleteServer({ name, busy, error, remove }: { name: string; busy: boolean; error: string; remove: (confirmation: string) => void }) {
  const [confirmation, setConfirmation] = useState('')
  const [submitted, setSubmitted] = useState(false)
  return <Dialog onOpenChange={open => { if (open) { setConfirmation(''); setSubmitted(false) } }}>
    <DialogTrigger asChild><Button variant="destructive" disabled={busy}><Trash2 /> 서버 삭제</Button></DialogTrigger>
    <DialogContent>
      <div className="tile danger-tile"><TriangleAlert /></div>
      <DialogTitle>서버를 영구 삭제할까요?</DialogTitle>
      <DialogDescription className="muted">
        이 서버의 월드, 플레이어 데이터, 백업이 영구 삭제됩니다. 삭제를 되돌릴 수 없습니다.
      </DialogDescription>
      <form onSubmit={event => {
        event.preventDefault()
        if (!busy && confirmation === name) {
          setSubmitted(true)
          remove(confirmation)
        }
      }}>
        {submitted && error && <p className="notice error" role="alert">{error}</p>}
        <label className="field"><span>확인하려면 <strong>{name}</strong> 입력</span>
          <input autoComplete="off" value={confirmation} onChange={event => setConfirmation(event.target.value)} required />
        </label>
        <div className="form-actions">
          <DialogClose asChild><Button variant="outline">닫기</Button></DialogClose>
          <Button type="submit" variant="destructive" disabled={busy || confirmation !== name}>{busy ? '삭제 중…' : '영구 삭제'}</Button>
        </div>
      </form>
    </DialogContent>
  </Dialog>
}

function ServerDetail({ server, domain, busy, error, back, save, action, remove, backupRevision, backupProgress, backupError, runBackup, runMods }: {
  server: Server; domain: string; busy: boolean; error: string; back: () => void
  save: (config: Config) => void; action: (action: Action) => void; remove: (confirmation: string) => void
  runMods: (work: () => Promise<void>) => Promise<void>
  backupRevision: number; backupProgress: boolean
  backupError: (failure: unknown) => string
  runBackup: (work: () => Promise<void>) => Promise<void>
}) {
  const saved = { ...server.config, ...server.pending }
  const [edits, setEdits] = useState<Partial<Config>>({})
  const config = { ...saved, ...edits }
  const fields = groups.flatMap(group => group.fields)
  const changes = fields.filter(({ key }) => saved[key] !== server.config[key])
  const dirty = fields.some(({ key }) => config[key] !== saved[key])
  const editable = server.status === 'Running' || server.status === 'Disabled'
  return <>
    <Back onClick={back} />
    <div className="page-heading detail-heading">
      <div><div className="server-title"><h1 tabIndex={-1}>{server.config.name}</h1><Badge status={server.status} /></div>
        <Address address={hostname(server.config, domain)} /></div>
      <div className="actions">
        <Power server={server} busy={busy} action={action} />
        {server.status === 'Running' && <Button variant="outline" disabled={busy} onClick={() => action('restart')}><RotateCw /> {server.pending ? '백업 후 재시작' : '재시작'}</Button>}
      </div>
    </div>
    {server.error && <p className="notice error" role="alert">{server.error}</p>}
    {server.pending && <section className="panel pending">
      <div className="section-heading"><div><h2>적용 대기 중인 변경</h2>
        <p className="muted">{server.status === 'Disabled' ? '서버를 시작하기 전에 자동으로 백업하고 저장된 변경을 적용합니다.' : '서버를 중지하고 자동으로 백업한 뒤 저장된 변경을 적용해 재시작합니다. 접속 중인 플레이어의 연결이 끊깁니다.'}</p></div>
        {editable && <Button variant="outline" disabled={busy} onClick={() => action('cancel')}>대기 중인 변경 취소</Button>}
      </div>
      {backupProgress && <p className="notice" role="status">변경 적용 전 자동 백업을 진행 중입니다…</p>}
      <dl>{changes.map(field => <div key={field.key}>
        <dt>{field.label}</dt>
        <dd>{displayValue(field, server.config[field.key])} <span aria-label="에서">→</span> <strong>{displayValue(field, saved[field.key])}</strong></dd>
      </div>)}</dl>
    </section>}
    {!editable && <p className="notice">{server.status === 'Failed' ? '실패 상태에서는 설정을 변경할 수 없습니다.' : '서버 시작이 완료되면 설정을 변경할 수 있습니다.'}</p>}
    <form className="detail-form" onSubmit={event => { event.preventDefault(); if (dirty && editable && !busy) save(config) }}>
      {groups.map((group, index) => <Settings key={group.title} index={index} config={config} domain={domain} disabled={!editable || busy}
        update={(key, value) => setEdits(current => ({ ...current, [key]: value }))} />)}
      <div className="form-actions">
        {dirty && <Button variant="outline" disabled={busy} onClick={() => setEdits({})}>편집 취소</Button>}
        <Button type="submit" disabled={!dirty || !editable || busy}>설정 저장</Button>
      </div>
    </form>
    {server.config.type === 'FABRIC' && <Mods server={server} busy={busy} editable={editable} run={runMods} />}
    <Backups id={server.id} busy={busy} revision={backupRevision} onError={backupError}
      run={(work, resetEdits) => runBackup(async () => {
        await work()
        if (resetEdits) setEdits({})
      })} />
    <section className="panel delete-section">
      <div><h2>서버 삭제</h2><p className="muted">서버와 월드 데이터를 영구 삭제합니다.</p></div>
      <DeleteServer name={server.config.name} busy={busy} error={error} remove={remove} />
    </section>
  </>
}

function App() {
  const [session, setSession] = useState<Session>()
  const [servers, setServers] = useState<Server[] | null>(null)
  const [route, setRoute] = useState<Route>({ page: 'list' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [listError, setListError] = useState('')
  const [editVersion, setEditVersion] = useState(0)
  const [backupRevision, setBackupRevision] = useState(0)
  const [backupProgress, setBackupProgress] = useState(false)
  const [loadingSession, setLoadingSession] = useState(true)
  const inFlight = useRef(false)
  const listGeneration = useRef(0)
  const headingRegion = useRef<HTMLElement>(null)
  const authenticated = session?.authenticated

  const expire = useCallback(() => {
    listGeneration.current++
    setSession(current => current && { ...current, authenticated: false })
    setServers(null)
    setRoute({ page: 'list' })
  }, [])

  const backupError = useCallback((failure: unknown) => {
    if (failure instanceof ApiError && failure.status === 401) expire()
    return message(failure)
  }, [expire])

  const refresh = useCallback(async () => {
    const generation = ++listGeneration.current
    try {
      const list = await api<Server[]>('servers')
      if (generation === listGeneration.current) {
        if (!Array.isArray(list)) throw new Error('서버 목록의 형식이 올바르지 않습니다.')
        setServers(list)
        setListError('')
      }
    } catch (failure) {
      if (generation !== listGeneration.current) return
      if (failure instanceof ApiError && failure.status === 401) expire()
      setListError(message(failure))
    }
  }, [expire])

  const loadSession = useCallback(async () => {
    setLoadingSession(true)
    setError('')
    try {
      setSession(await api<Session>('session'))
      return true
    } catch (failure) {
      setError(message(failure))
      return false
    } finally {
      setLoadingSession(false)
    }
  }, [])

  useEffect(() => { void loadSession() }, [loadSession])

  useEffect(() => {
    if (!authenticated || busy) return
    void refresh()
    const interval = window.setInterval(() => {
      if (!inFlight.current) void refresh()
    }, 5000)
    return () => window.clearInterval(interval)
  }, [authenticated, busy, refresh])

  const page = route.page
  useEffect(() => {
    if (page !== 'list') headingRegion.current?.querySelector('h1')?.focus()
  }, [page])

  function navigate(next: Route) {
    setError('')
    setRoute(next)
  }

  async function run(work: () => Promise<void>, requiresSession = true) {
    if (inFlight.current) return
    inFlight.current = true
    listGeneration.current++
    setBusy(true)
    setError('')
    try {
      await work()
    } catch (failure) {
      if (requiresSession && failure instanceof ApiError && failure.status === 401) expire()
      setError(message(failure))
    } finally {
      inFlight.current = false
      setBusy(false)
    }
  }

  function serverAction(id: string, action: Action) {
    void run(async () => {
      const appliesPending = (action === 'start' || action === 'restart') &&
        Boolean(servers?.find(item => item.id === id)?.pending)
      setBackupProgress(appliesPending)
      try {
        await api('servers/' + encodeURIComponent(id) + '/' + action, 'POST')
        if (action === 'cancel') setEditVersion(version => version + 1)
      } catch (failure) {
        if (appliesPending && !(failure instanceof ApiError && failure.status === 401)) {
          throw new Error('백업 및 변경 적용에 실패했습니다. ' + message(failure))
        }
        throw failure
      } finally {
        if (appliesPending) setBackupRevision(version => version + 1)
        setBackupProgress(false)
      }
      await refresh()
    })
  }

  const back = () => navigate({ page: 'list' })
  const server = route.page === 'detail' ? servers?.find(item => item.id === route.id) : undefined

  return <>
    <header className="topbar">
      <div className="shell topbar-inner">
        <Brand />
        {authenticated && <Button variant="ghost" disabled={busy} onClick={() => void run(async () => {
          await api('logout', 'POST')
          expire()
        })}><LogOut /> 로그아웃</Button>}
      </div>
    </header>
    <main ref={headingRegion} className="shell main">
      {error && <p className="notice error" role="alert">{error}</p>}
      {authenticated && listError && <div className="notice error" role="alert">
        {listError} <Button variant="outline" disabled={busy} onClick={() => void refresh()}>다시 시도</Button>
      </div>}
      {loadingSession ? <p role="status">세션을 확인하는 중…</p> :
        !session ? <Button onClick={() => void loadSession()}>다시 시도</Button> :
        !authenticated ? <Login busy={busy} login={password => void run(async () => {
          await api('login', 'POST', { password })
          await loadSession()
        }, false)} /> :
        route.page === 'list' ? <ServerList servers={servers} failed={Boolean(listError)} domain={session.baseDomain} busy={busy}
          create={() => navigate({ page: 'create' })} detail={id => navigate({ page: 'detail', id })} action={serverAction} /> :
        route.page === 'create' ? <CreateServer defaults={session.defaults} domain={session.baseDomain} busy={busy} back={back}
          save={config => void run(async () => {
            await api('servers', 'POST', config)
            back()
            await refresh()
          })} /> :
        server ? <ServerDetail key={server.id + ':' + editVersion} server={server} domain={session.baseDomain} busy={busy} error={error} back={back}
          action={action => serverAction(server.id, action)}
          backupRevision={backupRevision} backupProgress={backupProgress} backupError={backupError}
          runMods={work => run(async () => {
            await work()
            await refresh()
          })}
          runBackup={work => run(async () => {
            try {
              await work()
            } catch {
              // The backup panel displays operation failures.
            } finally {
              setBackupRevision(version => version + 1)
            }
          })}
          save={config => void run(async () => {
            await api('servers/' + encodeURIComponent(server.id), 'PUT', config)
            await refresh()
            setEditVersion(version => version + 1)
          })}
          remove={confirmation => void run(async () => {
            await api('servers/' + encodeURIComponent(server.id), 'DELETE', { confirmation })
            back()
            await refresh()
          })} /> : <><Back onClick={back} /><p role="status">서버를 찾을 수 없습니다.</p></>}
    </main>
  </>
}

function message(failure: unknown) {
  return failure instanceof TypeError ? '서버에 연결할 수 없습니다. 연결을 확인하고 다시 시도하세요.' :
    failure instanceof Error ? failure.message : '요청을 처리할 수 없습니다.'
}

createRoot(document.getElementById('root')!).render(<App />)
