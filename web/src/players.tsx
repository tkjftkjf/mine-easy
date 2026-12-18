import { useEffect, useState } from 'react'
import { Plus, X } from 'lucide-react'
import { api, type Players } from './api'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

export function PlayersSection({ id, disabled, run, onError }: {
  id: string
  disabled: boolean
  run: (work: () => Promise<void>) => Promise<void>
  onError: (failure: unknown) => string
}) {
  const path = 'servers/' + encodeURIComponent(id) + '/players'
  const [players, setPlayers] = useState<Players>()
  const [loadError, setLoadError] = useState('')
  const [name, setName] = useState('')

  useEffect(() => {
    let active = true
    api<Players>(path).then(value => { if (active) setPlayers(value) })
      .catch(failure => { if (active) setLoadError(onError(failure)) })
    return () => { active = false }
  }, [path, onError])

  if (!players) return loadError ? <Alert variant="destructive" role="alert"><AlertDescription>플레이어 목록을 불러오지 못했습니다. {loadError}</AlertDescription></Alert>
    : <p role="status" className="text-sm text-muted-foreground">플레이어 목록을 불러오는 중…</p>

  const whitelist = players.whitelist ?? [], ops = players.ops ?? []
  const same = (a: string) => (b: string) => a.toLowerCase() === b.toLowerCase()
  // One list for both: whitelisted names plus ops that are not whitelisted.
  const names = [...whitelist, ...ops.filter(op => !whitelist.some(same(op)))]
  const save = (next: Partial<Players>, done?: () => void) => run(async () => {
    setPlayers(await api<Players>(path, 'PUT', {
      whitelistEnabled: next.whitelistEnabled ?? players.whitelistEnabled,
      whitelist: next.whitelist ?? whitelist,
      ops: next.ops ?? ops,
    }))
    done?.()
  })

  return <Card>
    <CardHeader>
      <CardTitle><h3>화이트리스트·OP</h3></CardTitle>
      <CardDescription>{players.applied ? '변경하면 실행 중인 서버에 바로 반영됩니다.' : '저장한 내용은 다음에 서버를 시작할 때 적용됩니다.'}</CardDescription>
    </CardHeader>
    <CardContent className="grid gap-4">
      {players.error && <Alert variant="destructive" role="alert"><AlertDescription>서버에 반영하지 못했습니다. {players.error}</AlertDescription></Alert>}
      <div className="flex items-center justify-between gap-3 rounded-md border px-3 py-2">
        <div>
          <Label htmlFor="whitelist-enabled">화이트리스트 사용</Label>
          <p className="text-xs text-muted-foreground">켜면 목록에 있는 플레이어만 접속할 수 있습니다.</p>
        </div>
        <Switch id="whitelist-enabled" checked={players.whitelistEnabled} disabled={disabled}
          onCheckedChange={checked => void save({ whitelistEnabled: checked })} />
      </div>
      <form className="flex gap-2" onSubmit={event => {
        event.preventDefault()
        const value = name.trim()
        if (names.some(same(value))) return setName('')
        void save({ whitelist: [...whitelist, value] }, () => setName(''))
      }}>
        <Input aria-label="플레이어 이름" placeholder="Minecraft 이름 (영문·숫자·_ 3~16자)" required pattern="[A-Za-z0-9_]{3,16}"
          value={name} disabled={disabled} onChange={event => setName(event.target.value)} />
        <Button type="submit" variant="outline" disabled={disabled}><Plus /> 추가</Button>
      </form>
      {names.length === 0 ? <p className="rounded-md border border-dashed p-6 text-center text-sm text-muted-foreground">등록된 플레이어가 없습니다.</p> : <ul className="divide-y border-y">
        {names.map(player => {
          const op = ops.some(same(player))
          return <li key={player} className="flex items-center justify-between gap-3 py-2">
            <span className="truncate font-mono text-sm">{player}</span>
            <div className="flex items-center gap-3">
              <div className="flex items-center gap-2">
                <Switch id={'op-' + player} checked={op} disabled={disabled}
                  onCheckedChange={checked => void save({ ops: checked ? [...ops, player] : ops.filter(item => !same(player)(item)) })} />
                <Label htmlFor={'op-' + player}>OP</Label>
              </div>
              <Button variant="ghost" size="icon-sm" aria-label={player + ' 제거'} title="제거" disabled={disabled}
                onClick={() => void save({ whitelist: whitelist.filter(item => !same(player)(item)), ops: ops.filter(item => !same(player)(item)) })}><X /></Button>
            </div>
          </li>
        })}
      </ul>}
    </CardContent>
  </Card>
}
