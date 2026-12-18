import type { Config } from './api'

type Field = {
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
    { key: 'version', label: 'Minecraft 버전', hint: '예: 1.21.4' },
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

export function displayValue(field: Field, value: Config[keyof Config]) {
  if (typeof value === 'boolean') return value ? '켜짐' : '꺼짐'
  return field.options?.[String(value)] ?? (String(value) || '비어 있음')
}

export function Settings({ index, config, domain, update, disabled }: {
  index: number
  config: Config
  domain: string
  update: (key: keyof Config, value: Config[keyof Config]) => void
  disabled: boolean
}) {
  const group = groups[index]
  return <fieldset className="panel settings" disabled={disabled}>
    <legend className="sr-only">{group.title}</legend>
    <h2>{group.title}</h2>
    <p className="muted">{group.description}</p>
    <div className="fields">
      {group.fields.map(field => {
        const value = config[field.key]
        const hint = field.key === 'subdomain' && domain ? '접속 주소: ' + (value || '서브도메인') + '.' + domain : field.hint
        const hintId = hint ? field.key + '-hint' : undefined
        if (field.kind === 'boolean') return <label className="toggle" key={field.key}>
          {field.label}
          <input type="checkbox" checked={Boolean(value)} onChange={event => update(field.key, event.target.checked)} />
        </label>
        return <label className="field" key={field.key}>
          <span>{field.label}</span>
          {field.options ? <select required value={String(value)} aria-describedby={hintId} onChange={event => update(field.key, event.target.value)}>
            {!Object.hasOwn(field.options, String(value)) && <option value={String(value)}>{String(value) || '선택'}</option>}
            {Object.entries(field.options).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
          </select> : <input
            type={field.kind === 'number' ? 'number' : 'text'}
            required={!field.optional}
            min={field.kind === 'number' ? 0 : undefined}
            pattern={field.key === 'subdomain' ? '[a-z0-9](?:[a-z0-9\\-]{0,61}[a-z0-9])?' : undefined}
            value={Number.isNaN(value) ? '' : String(value)}
            aria-describedby={hintId}
            onChange={event => update(field.key, field.kind === 'number' ? event.target.valueAsNumber : event.target.value)}
          />}
          {hint && <small id={hintId}>{hint}</small>}
        </label>
      })}
    </div>
  </fieldset>
}
