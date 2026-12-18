import { Link } from '@tanstack/react-router'
import { ChevronRight, Plus, Server as ServerGlyph } from 'lucide-react'
import type { Config, Server } from '../api'
import { hostname, useApp } from '../app'
import { ServerIcon } from '../icon'
import { Address, deletionStep, Power, StatusBadge } from '../common'
import { displayValue, fields } from '../settings'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

export function ServersPage() {
  const { servers, domain, busy, listError, serverAction } = useApp()
  return <>
    <div className="flex flex-wrap items-end justify-between gap-3">
      <div>
        <h1 tabIndex={-1} className="text-2xl font-bold tracking-tight outline-none">서버 {servers && <span className="text-muted-foreground">{servers.length}</span>}</h1>
        <p className="text-sm text-muted-foreground">Minecraft 서버를 만들고 관리하세요.</p>
      </div>
      <Button asChild><Link to="/new"><Plus /> 새 서버</Link></Button>
    </div>
    {servers === null ? !listError && <div role="status" aria-label="서버 목록을 불러오는 중" className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
      <Skeleton className="h-40" /><Skeleton className="h-40" />
    </div> : servers.length === 0 ? <Card className="items-center py-12 text-center">
      <div className="grid size-12 place-items-center rounded-md bg-primary/15 text-primary"><ServerGlyph /></div>
      <CardHeader className="w-full"><CardTitle><h2>첫 서버를 만들어 보세요</h2></CardTitle>
        <CardDescription>서버 이름과 접속 주소를 정한 뒤 새 월드를 시작할 수 있습니다.</CardDescription></CardHeader>
      <Button asChild><Link to="/new"><Plus /> 새 서버</Link></Button>
    </Card> : <ul className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
      {servers.map(server => <li key={server.id}><Card className="h-full">
        <CardHeader>
          <CardTitle className="flex min-w-0 items-center gap-2"><ServerIcon server={server} /><h2 className="truncate">{server.config.name}</h2></CardTitle>
          <CardAction><StatusBadge status={server.status} operation={server.operation} /></CardAction>
          <CardDescription>{server.config.type === 'FABRIC' ? 'Fabric' : 'Vanilla'} · {server.config.version}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3">
          <Address address={hostname(server.config, domain)} />
          <Overview server={server} />
          {server.error && <p className={cn('text-sm break-words', server.status === 'Deleting' ? 'text-muted-foreground' : 'text-destructive')}>{server.status === 'Deleting' ? deletionStep(server.error) : server.error}</p>}
        </CardContent>
        <CardFooter className="mt-auto flex-wrap gap-2">
          <Power server={server} busy={busy} action={action => serverAction(server.id, action)} />
          <Button variant="ghost" className="ml-auto" asChild>
            <Link to="/servers/$id" params={{ id: server.id }}>관리 <ChevronRight /></Link>
          </Button>
        </CardFooter>
      </Card></li>)}
    </ul>}
  </>
}

function Overview({ server }: { server: Server }) {
  const config = server.config
  const show = (key: keyof Config) => displayValue(fields.find(field => field.key === key)!, config[key])

  const rows: [string, string][] = [
    ['게임', show('mode') + ' · ' + show('difficulty') + ' · 최대 ' + config.maxPlayers + '명'],
    ['리소스', 'CPU ' + config.cpu + ' · 힙 ' + config.heap + ' · ' + config.storage],
    ...(config.type === 'FABRIC' ? [['모드', (config.mods?.length ?? 0) + '개'] as [string, string]] : []),
  ]
  return <dl className="grid gap-1 border-t pt-3 text-sm">
    {rows.map(([label, value]) => <div key={label} className="flex justify-between gap-3">
      <dt className="shrink-0 text-muted-foreground">{label}</dt><dd className="text-right font-medium break-all">{value}</dd>
    </div>)}
  </dl>
}
