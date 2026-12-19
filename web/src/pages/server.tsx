import { useState, type ReactNode } from 'react'
import { useNavigate, useParams } from '@tanstack/react-router'
import { Trash2, TriangleAlert } from 'lucide-react'
import { api, type Config, type Server } from '../api'
import { hostname, useApp } from '../app'
import { Backups } from '../backups'
import { IconField, ServerIcon } from '../icon'
import { Mods } from '../mods'
import { ModFiles } from '../mod-files'
import { PlayersSection } from '../players'
import { Address, deletionStep, Power, StatusBadge } from '../common'
import { displayValue, fields, Settings, groups } from '../settings'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export function useServer() {
  const { id } = useParams({ from: '/servers/$id' })
  return useApp().servers!.find(item => item.id === id)!
}

/** Rows that differ between the running config and the saved pending config. */
function pendingChanges(server: Server) {
  if (!server.pending) return []
  const pending = server.pending
  const rows = fields.filter(({ key }) => pending[key] !== server.config[key])
    .map(field => ({ label: field.label, from: displayValue(field, server.config[field.key]), to: displayValue(field, pending[field.key]) }))
  const before = server.config.mods ?? [], after = pending.mods ?? []
  if (JSON.stringify(before) !== JSON.stringify(after)) rows.push({ label: 'Fabric 모드', from: before.length + '개', to: after.length + '개' })
  if ((pending.iconHash ?? '') !== (server.config.iconHash ?? '')) rows.push({ label: '서버 아이콘', from: server.config.iconHash ? '있음' : '없음', to: pending.iconHash ? '새 아이콘' : '없음' })
  for (const file of server.pendingFiles ?? []) rows.push({ label: file, from: '모드 설정', to: '수정됨' })
  return rows
}

export function ServerPage() {
  const { id } = useParams({ from: '/servers/$id' })
  const { servers, domain, busy, backupProgress, serverAction, run, backupError } = useApp()
  const server = servers?.find(item => item.id === id)
  if (!server) return <p role="status" className="text-muted-foreground">{servers ? '서버를 찾을 수 없습니다.' : '서버 정보를 불러오는 중…'}</p>
  const changes = pendingChanges(server).length
  return <>
    <header className="flex flex-wrap items-end justify-between gap-3">
      <div className="grid min-w-0 gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <ServerIcon server={server} className="size-8" />
          <h1 tabIndex={-1} className="truncate text-2xl font-bold tracking-tight outline-none">{server.config.name}</h1>
          <StatusBadge status={server.status} operation={server.operation} />
          {changes > 0 && <Badge variant="outline" className="border-warning text-warning">대기 변경 {changes}</Badge>}
        </div>
        <Address address={hostname(server.config, domain)} />
      </div>
      <div className="flex flex-wrap gap-2"><Power server={server} busy={busy} restart action={action => serverAction(server.id, action)} /></div>
    </header>
    {backupProgress && <Alert role="status"><AlertDescription>변경 적용 전 자동 백업을 진행 중입니다…</AlertDescription></Alert>}
    {server.status === 'Deleting' ? <Alert role="status"><AlertDescription className="break-words">서버를 삭제하는 중입니다. 끝나면 목록에서 사라집니다.{server.error && ' (' + deletionStep(server.error) + ')'}</AlertDescription></Alert> :
      server.error && <Alert variant="destructive" role="alert"><TriangleAlert /><AlertDescription className="break-words">{server.error}</AlertDescription></Alert>}
    <Section title="서버 설정"><SettingsPage /></Section>
    <Section title="플레이어"><PlayersSection id={server.id} disabled={busy || server.status === 'Deleting'} run={run} onError={backupError} /></Section>
    {server.config.type === 'FABRIC' && <Section title="Fabric 모드"><ModFiles key={server.id} server={server} /><ModsPage /></Section>}
    <Section title="백업"><BackupsPage /></Section>
    <Card className="border-destructive/40">
      <CardHeader>
        <CardTitle><h2>서버 삭제</h2></CardTitle>
        <CardDescription>서버와 월드, 플레이어 데이터, 백업을 영구 삭제합니다. 삭제를 되돌릴 수 없습니다.</CardDescription>
        <CardAction><DeleteServer server={server} /></CardAction>
      </CardHeader>
    </Card>
  </>
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return <section className="mt-4 grid gap-4">
    <h2 className="border-b pb-2 text-lg font-semibold">{title}</h2>
    {children}
  </section>
}

function DeleteServer({ server }: { server: Server }) {
  const { busy, error, run, refresh } = useApp()
  const navigate = useNavigate()
  const name = server.config.name
  const [confirmation, setConfirmation] = useState('')
  const [submitted, setSubmitted] = useState(false)
  return <Dialog onOpenChange={open => { if (open) { setConfirmation(''); setSubmitted(false) } }}>
    <DialogTrigger asChild><Button variant="destructive" disabled={busy}><Trash2 /> {server.status === 'Deleting' ? '삭제 다시 시도' : '서버 삭제'}</Button></DialogTrigger>
    <DialogContent>
      <form className="grid gap-4" onSubmit={event => {
        event.preventDefault()
        if (busy || confirmation !== name) return
        setSubmitted(true)
        void run(async () => {
          await api('servers/' + encodeURIComponent(server.id), 'DELETE', { confirmation })
          await navigate({ to: '/' })
          await refresh()
        })
      }}>
        <DialogHeader>
          <DialogTitle>서버를 영구 삭제할까요?</DialogTitle>
          <DialogDescription>이 서버의 월드, 플레이어 데이터, 백업이 영구 삭제됩니다. 삭제를 되돌릴 수 없습니다.</DialogDescription>
        </DialogHeader>
        {submitted && error && <Alert variant="destructive" role="alert"><AlertDescription>{error}</AlertDescription></Alert>}
        <div className="grid gap-2">
          <Label htmlFor="delete-confirmation">확인하려면 <strong>{name}</strong> 입력</Label>
          <Input id="delete-confirmation" autoComplete="off" required value={confirmation} onChange={event => setConfirmation(event.target.value)} />
        </div>
        <DialogFooter>
          <DialogClose asChild><Button variant="outline">닫기</Button></DialogClose>
          <Button type="submit" variant="destructive" disabled={busy || confirmation !== name}>{busy ? '삭제 중…' : '영구 삭제'}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function SettingsPage() {
  const server = useServer()
  const { editVersion } = useApp()
  return <SettingsForm key={server.id + ':' + editVersion} server={server} />
}

function SettingsForm({ server }: { server: Server }) {
  const { domain, busy, run, refresh, serverAction, setEditVersion } = useApp()
  const saved = { ...server.config, ...server.pending }
  const [edits, setEdits] = useState<Partial<Config>>({})
  const config = { ...saved, ...edits }
  const changes = pendingChanges(server)
  const dirty = fields.filter(({ key }) => config[key] !== saved[key]).length
  const editable = server.status === 'Running' || server.status === 'Disabled'

  return <>
    {changes.length > 0 && <Card className="border-warning/60">
      <CardHeader>
        <CardTitle><h3>적용 대기 중인 변경</h3></CardTitle>
        <CardDescription>{server.status === 'Disabled'
          ? '서버를 시작하기 전에 자동으로 백업하고 저장된 변경을 적용합니다.'
          : '재시작할 때 서버를 중지하고 자동으로 백업한 뒤 저장된 변경을 적용합니다. 접속 중인 플레이어의 연결이 끊깁니다.'}</CardDescription>
        {editable && <CardAction><Button variant="outline" size="sm" disabled={busy} onClick={() => serverAction(server.id, 'cancel')}>변경 취소</Button></CardAction>}
      </CardHeader>
      <CardContent>
        <dl className="grid text-sm">{changes.map(row => <div key={row.label} className="grid grid-cols-[minmax(0,1fr)_minmax(0,2fr)] gap-3 border-t py-2">
          <dt className="text-muted-foreground">{row.label}</dt>
          <dd className="break-words">{row.from} <span aria-label="에서">→</span> <strong>{row.to}</strong></dd>
        </div>)}</dl>
      </CardContent>
    </Card>}
    {!editable && <Alert><AlertDescription>{server.status === 'Failed' ? '실패 상태에서는 설정을 변경할 수 없습니다.' : server.status === 'Maintenance' ? '백업·복원 작업이 끝나면 설정을 변경할 수 있습니다.' : server.status === 'Deleting' ? '서버를 삭제하는 중입니다.' : '서버 시작이 완료되면 설정을 변경할 수 있습니다.'}</AlertDescription></Alert>}
    <form className="grid gap-4" onSubmit={event => {
      event.preventDefault()
      if (!dirty || !editable || busy) return
      void run(async () => {
        await api('servers/' + encodeURIComponent(server.id), 'PUT', config)
        await refresh()
        setEditVersion(version => version + 1)
      })
    }}>
      {groups.map((group, index) => <Settings key={group.title} index={index} config={config} domain={domain} disabled={!editable || busy}
        extra={index === 0 && <IconField server={server} disabled={!editable || busy} run={run} refresh={refresh} />}
        update={(key, value) => setEdits(current => ({ ...current, [key]: value }))} />)}
      {dirty > 0 && <div className="sticky bottom-4 z-10 flex flex-wrap items-center justify-between gap-2 rounded-md border bg-card p-3 shadow-[0_2px_0_var(--block),0_8px_24px_rgb(0_0_0/0.15)]" role="region" aria-label="저장하지 않은 변경">
        <p className="text-sm"><strong>{dirty}개</strong> 설정이 바뀌었습니다. 재시작이 필요한 변경은 저장 후 대기 상태가 됩니다.</p>
        <div className="flex gap-2">
          <Button variant="outline" disabled={busy} onClick={() => setEdits({})}>되돌리기</Button>
          <Button type="submit" disabled={!editable || busy}>{busy ? '저장 중…' : '저장'}</Button>
        </div>
      </div>}
    </form>
  </>
}

function ModsPage() {
  const server = useServer()
  const { busy, run, refresh } = useApp()
  return <Mods server={server} busy={busy} editable={server.status === 'Running' || server.status === 'Disabled'}
    run={work => run(async () => {
      await work()
      await refresh()
    })} />
}

function BackupsPage() {
  const server = useServer()
  const { busy, run, backupRevision, setBackupRevision, backupError } = useApp()
  return <Backups id={server.id} busy={busy || server.status === 'Deleting'} revision={backupRevision} onError={backupError}
    run={work => run(async () => {
      try {
        await work()
      } catch {
        // The backup panel displays operation failures.
      } finally {
        setBackupRevision(version => version + 1)
      }
    })} />
}
