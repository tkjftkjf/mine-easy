import { useState } from 'react'
import { useNavigate, useParams } from '@tanstack/react-router'
import { Trash2, TriangleAlert } from 'lucide-react'
import { api, type Config, type Server } from '../api'
import { hostname, useApp, type Action } from '../app'
import { Backups } from '../backups'
import { Address, Power, StatusBadge } from '../common'
import { Mods } from '../mods'
import { displayValue, groups, Settings } from '../settings'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from '@/components/ui/dialog'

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

export function ServerPage() {
  const { id } = useParams({ from: '/servers/$id' })
  const { servers, editVersion } = useApp()
  const server = servers?.find(item => item.id === id)
  if (!server) return <p role="status">{servers ? '서버를 찾을 수 없습니다.' : '서버 정보를 불러오는 중…'}</p>
  return <ServerDetail key={server.id + ':' + editVersion} server={server} />
}

function ServerDetail({ server }: { server: Server }) {
  const { domain, busy, error, run, refresh, serverAction, setEditVersion, backupRevision, setBackupRevision, backupProgress, backupError } = useApp()
  const navigate = useNavigate()
  const action = (value: Action) => serverAction(server.id, value)
  const save = (config: Config) => void run(async () => {
    await api('servers/' + encodeURIComponent(server.id), 'PUT', config)
    await refresh()
    setEditVersion(version => version + 1)
  })
  const remove = (confirmation: string) => void run(async () => {
    await api('servers/' + encodeURIComponent(server.id), 'DELETE', { confirmation })
    await navigate({ to: '/' })
    await refresh()
  })
  const runMods = (work: () => Promise<void>) => run(async () => {
    await work()
    await refresh()
  })
  const runBackup = (work: () => Promise<void>) => run(async () => {
    try {
      await work()
    } catch {
      // The backup panel displays operation failures.
    } finally {
      setBackupRevision(version => version + 1)
    }
  })
  const saved = { ...server.config, ...server.pending }
  const [edits, setEdits] = useState<Partial<Config>>({})
  const config = { ...saved, ...edits }
  const fields = groups.flatMap(group => group.fields)
  const changes = fields.filter(({ key }) => saved[key] !== server.config[key])
  const dirty = fields.some(({ key }) => config[key] !== saved[key])
  const editable = server.status === 'Running' || server.status === 'Disabled'
  return <>
    <div className="page-heading detail-heading">
      <div><div className="server-title"><h1 tabIndex={-1}>{server.config.name}</h1><StatusBadge status={server.status} /></div>
        <Address address={hostname(server.config, domain)} /></div>
      <div className="actions">
        <Power server={server} busy={busy} action={action} restart />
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

