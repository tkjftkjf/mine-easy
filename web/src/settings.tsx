import type { ReactNode } from 'react'
import type { Config } from './api'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'

export type Field = {
  key: keyof Config
  label: string
  kind?: 'number' | 'boolean'
  options?: Record<string, string>
  optional?: boolean
  hint?: string
}

export const groups: { title: string; description: string; fields: Field[] }[] = [
  { title: '기본 설정', description: '서버 이름과 접속 주소, Minecraft 버전을 설정합니다.', fields: [
    { key: 'name', label: '서버 이름' },
    { key: 'subdomain', label: '서브도메인' },
    { key: 'type', label: '서버 유형', options: { VANILLA: 'Vanilla', FABRIC: 'Fabric' } },
    { key: 'version', label: 'Minecraft 버전', hint: '예: 26.4.1' },
    { key: 'motd', label: '서버 메시지 (MOTD)', optional: true },
  ] },
  { title: '게임 설정', description: '월드와 플레이 규칙을 설정합니다.', fields: [
    { key: 'mode', label: '게임 모드', options: { survival: '서바이벌', creative: '크리에이티브', adventure: '모험', spectator: '관전자' } },
    { key: 'difficulty', label: '난이도', options: { peaceful: '평화로움', easy: '쉬움', normal: '보통', hard: '어려움' } },
    { key: 'maxPlayers', label: '최대 인원', kind: 'number' },
    { key: 'seed', label: '월드 시드', optional: true, hint: '새 월드를 생성할 때 사용합니다.' },
    { key: 'viewDistance', label: '시야 거리 (청크)', kind: 'number' },
    { key: 'simulationDistance', label: '시뮬레이션 거리 (청크)', kind: 'number' },
    { key: 'spawnProtection', label: '스폰 보호 범위 (블록)', kind: 'number' },
    { key: 'pvp', label: 'PvP 허용', kind: 'boolean' },
    { key: 'hardcore', label: '하드코어', kind: 'boolean' },
    { key: 'allowFlight', label: '비행 허용', kind: 'boolean' },
  ] },
  { title: '리소스 설정', description: '서버에 할당할 CPU, JVM 힙, 저장 공간을 설정합니다.', fields: [
    { key: 'cpu', label: 'CPU', hint: '예: 1 또는 500m' },
    { key: 'heap', label: 'JVM 힙', hint: '예: 2G' },
    { key: 'storage', label: '스토리지', hint: '예: 10Gi' },
  ] },
]

export const fields = groups.flatMap(group => group.fields)

export function displayValue(field: Field, value: Config[keyof Config]) {
  if (typeof value === 'boolean') return value ? '켜짐' : '꺼짐'
  return field.options?.[String(value)] ?? (String(value) || '비어 있음')
}

export function Settings({ index, config, domain, update, disabled, extra }: {
  index: number
  config: Config
  domain: string
  update: (key: keyof Config, value: Config[keyof Config]) => void
  disabled: boolean
  extra?: ReactNode
}) {
  const group = groups[index]
  return <Card>
    <CardHeader>
      <CardTitle><h3>{group.title}</h3></CardTitle>
      <CardDescription>{group.description}</CardDescription>
    </CardHeader>
    <CardContent>
      <fieldset disabled={disabled} className="grid gap-x-5 gap-y-4 sm:grid-cols-2">
        <legend className="sr-only">{group.title}</legend>
        {extra}
        {group.fields.map(field => {
          const id = 'field-' + field.key
          const value = config[field.key]
          const hint = field.key === 'subdomain' && domain ? '접속 주소: ' + (value || '서브도메인') + '.' + domain : field.hint
          const hintId = hint ? id + '-hint' : undefined
          if (field.kind === 'boolean') return <div key={field.key} className="flex min-h-9 items-center justify-between gap-3 rounded-md border px-3 py-2">
            <Label htmlFor={id}>{field.label}</Label>
            <Switch id={id} checked={Boolean(value)} disabled={disabled} onCheckedChange={checked => update(field.key, checked)} />
          </div>
          return <div key={field.key} className="grid content-start gap-2">
            <Label htmlFor={id}>{field.label}</Label>
            {field.options ? <Select required value={String(value)} disabled={disabled} onValueChange={next => update(field.key, next)}>
              <SelectTrigger id={id} className="w-full" aria-describedby={hintId}><SelectValue placeholder="선택" /></SelectTrigger>
              <SelectContent>
                {String(value) && !Object.hasOwn(field.options, String(value)) && <SelectItem value={String(value)}>{String(value)}</SelectItem>}
                {Object.entries(field.options).map(([key, label]) => <SelectItem key={key} value={key}>{label}</SelectItem>)}
              </SelectContent>
            </Select> : <Input
              id={id}
              type={field.kind === 'number' ? 'number' : 'text'}
              required={!field.optional}
              min={field.kind === 'number' ? 0 : undefined}
              pattern={field.key === 'subdomain' ? '[a-z0-9](?:[a-z0-9\\-]{0,61}[a-z0-9])?' : undefined}
              value={Number.isNaN(value) ? '' : String(value)}
              aria-describedby={hintId}
              onChange={event => update(field.key, field.kind === 'number' ? event.target.valueAsNumber : event.target.value)}
            />}
            {hint && <p id={hintId} className="text-xs break-words text-muted-foreground">{hint}</p>}
          </div>
        })}
      </fieldset>
    </CardContent>
  </Card>
}

export function Summary({ config }: { config: Config }) {
  return <dl className="grid gap-x-6 text-sm sm:grid-cols-2">
    {fields.map(field => <div key={field.key} className="flex justify-between gap-3 border-b py-2">
      <dt className="text-muted-foreground">{field.label}</dt>
      <dd className="text-right font-medium break-all">{displayValue(field, config[field.key])}</dd>
    </div>)}
  </dl>
}
