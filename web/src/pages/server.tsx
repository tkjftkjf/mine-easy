import { useEffect, useState } from 'react'
import { Link, Outlet, useNavigate, useParams } from '@tanstack/react-router'
import { Trash2, TriangleAlert } from 'lucide-react'
import { api, type Backup, type Config, type Server } from '../api'
import { hostname, useApp } from '../app'
import { Backups } from '../backups'
import { Mods } from '../mods'
import { Address, Power, StatusBadge } from '../common'
import { displayValue, fields, Settings, groups } from '../settings'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export const sections = [
  { to: '/servers/$id', label: '개요' },
  { to: '/servers/$id/settings', label: '설정' },
  { to: '/servers/$id/mods', label: '모드', fabric: true },
  { to: '/servers/$id/backups', label: '백업' },
] as const

export const dateFormat = new Intl.DateTimeFormat('ko-KR', { dateStyle: 'medium', timeStyle: 'short' })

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
  return rows
}

export function ServerLayout() {
  const { id } = useParams({ from: '/servers/$id' })
  const { servers, domain, busy, backupProgress, serverAction } = useApp()
  const server = servers?.find(item => item.id === id)
  if (!server) return <p role="status" className="text-muted-foreground">{servers ? '서버를 찾을 수 없습니다.' : '서버 정보를 불러오는 중…'}</p>
  const changes = pendingChanges(server).length
  return <>
    <header className="flex flex-wrap items-end justify-between gap-3">
      <div className="grid min-w-0 gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <h1 tabIndex={-1} className="truncate text-2xl font-bold tracking-tight outline-none">{server.config.name}</h1>
          <StatusBadge status={server.status} />
          {changes > 0 && <Badge asChild variant="outline" className="border-warning text-warning">
            <Link to="/servers/$id/settings" params={{ id }}>대기 변경 {changes}</Link>
          </Badge>}
        </div>
        <Address address={hostname(server.config, domain)} />
      </div>
      <div className="flex flex-wrap gap-2"><Power server={server} busy={busy} restart action={action => serverAction(server.id, action)} /></div>
    </header>
    {backupProgress && <Alert role="status"><AlertDescription>변경 적용 전 자동 백업을 진행 중입니다…</AlertDescription></Alert>}
    {server.error && <Alert variant="destructive" role="alert"><TriangleAlert /><AlertDescription className="break-words">{server.error}</AlertDescription></Alert>}
    <Outlet />
  </>
}

function Facts({ rows }: { rows: [string, string][] }) {
  return <dl className="grid gap-1 text-sm">
    {rows.map(([label, value]) => <div key={label} className="flex justify-between gap-3">
      <dt className="text-muted-foreground">{label}</dt><dd className="font-medium break-all">{value}</dd>
    </div>)}
  </dl>
}

export function OverviewPage() {
  const server = useServer()
  const { backupRevision, backupError } = useApp()
  const [latest, setLatest] = useState<Backup | null | string>()
  const config = server.config
  const field = (key: keyof Config) => displayValue(fields.find(item => item.key === key)!, config[key])

  useEffect(() => {
    let active = true
    api<Backup[]>('servers/' + encodeURIComponent(server.id) + '/backups').then(list => {
      if (active) setLatest(list.reduce<Backup | null>((a, b) => !a || Date.parse(b.createdAt) > Date.parse(a.createdAt) ? b : a, null))
    }).catch(failure => { if (active) setLatest(backupError(failure)) })
    return () => { active = false }
  }, [server.id, backupRevision, backupError])

  const card = (title: string, rows: [string, string][], to?: (typeof sections)[number]['to']) => <Card size="sm">
    <CardHeader>
      <CardTitle><h2>{title}</h2></CardTitle>
      {to && <CardAction><Button variant="link" size="sm" asChild><Link to={to} params={{ id: server.id }}>관리</Link></Button></CardAction>}
    </CardHeader>
    <CardContent><Facts rows={rows} /></CardContent>
  </Card>

  return <div className="grid gap-4 sm:grid-cols-2">
    {card('서버', [['유형', field('type')], ['버전', config.version], ['MOTD', field('motd')]], '/servers/$id/settings')}
    {card('게임', [['게임 모드', field('mode')], ['난이도', field('difficulty')], ['최대 인원', String(config.maxPlayers)]], '/servers/$id/settings')}
    {card('리소스', [['CPU', config.cpu], ['JVM 힙', config.heap], ['스토리지', config.storage]], '/servers/$id/settings')}
    {card('데이터', [
      ...(config.type === 'FABRIC' ? [['설치된 모드', (config.mods?.length ?? 0) + '개'] as [string, string]] : []),
      ['최근 백업', latest === undefined ? '불러오는 중…' : typeof latest === 'string' ? '확인 실패' : latest ? dateFormat.format(new Date(latest.createdAt)) : '없음'],
    ], '/servers/$id/backups')}
  </div>
}

function DeleteServer({ server }: { server: Server }) {
  const { busy, error, run, refresh } = useApp()
  const navigate = useNavigate()
  const name = server.config.name
  const [confirmation, setConfirmation] = useState('')
  const [submitted, setSubmitted] = useState(false)
  return <Dialog onOpenChange={open => { if (open) { setConfirmation(''); setSubmitted(false) } }}>
    <DialogTrigger asChild><Button variant="destructive" disabled={busy}><Trash2 /> 서버 삭제</Button></DialogTrigger>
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

export function SettingsPage() {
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
        <CardTitle><h2>적용 대기 중인 변경</h2></CardTitle>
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
    {!editable && <Alert><AlertDescription>{server.status === 'Failed' ? '실패 상태에서는 설정을 변경할 수 없습니다.' : '서버 시작이 완료되면 설정을 변경할 수 있습니다.'}</AlertDescription></Alert>}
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
        update={(key, value) => setEdits(current => ({ ...current, [key]: value }))} />)}
      {dirty > 0 && <div className="sticky bottom-4 z-10 flex flex-wrap items-center justify-between gap-2 rounded-md border bg-card p-3 shadow-[0_2px_0_var(--block),0_8px_24px_rgb(0_0_0/0.15)]" role="region" aria-label="저장하지 않은 변경">
        <p className="text-sm"><strong>{dirty}개</strong> 설정이 바뀌었습니다. 재시작이 필요한 변경은 저장 후 대기 상태가 됩니다.</p>
        <div className="flex gap-2">
          <Button variant="outline" disabled={busy} onClick={() => setEdits({})}>되돌리기</Button>
          <Button type="submit" disabled={!editable || busy}>{busy ? '저장 중…' : '저장'}</Button>
        </div>
      </div>}
    </form>
    <Card className="border-destructive/40">
      <CardHeader>
        <CardTitle><h2>위험 구역</h2></CardTitle>
        <CardDescription>서버와 월드 데이터, 백업을 영구 삭제합니다.</CardDescription>
        <CardAction><DeleteServer server={server} /></CardAction>
      </CardHeader>
    </Card>
  </>
}

export function NotFabric() {
  return <Alert><AlertTitle>Fabric 서버가 아닙니다</AlertTitle><AlertDescription>모드는 Fabric 서버에서만 설치할 수 있습니다. 설정에서 서버 유형을 바꿀 수 있습니다.</AlertDescription></Alert>
}

export function ModsPage() {
  const server = useServer()
  const { busy, run, refresh } = useApp()
  if (server.config.type !== 'FABRIC') return <NotFabric />
  return <Mods server={server} busy={busy} editable={server.status === 'Running' || server.status === 'Disabled'}
    run={work => run(async () => {
      await work()
      await refresh()
    })} />
}

export function BackupsPage() {
  const server = useServer()
  const { busy, run, backupRevision, setBackupRevision, backupError } = useApp()
  return <Backups id={server.id} busy={busy} revision={backupRevision} onError={backupError}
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
