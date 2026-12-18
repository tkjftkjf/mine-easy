import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ArrowRight, Check } from 'lucide-react'
import { api, type Config } from '../api'
import { useApp } from '../app'
import { groups, Settings } from '../settings'
import { Button } from '@/components/ui/button'

export function CreatePage() {
  const { session, domain, busy, run, refresh } = useApp()
  const navigate = useNavigate()
  const back = () => void navigate({ to: '/' })
  const save = (config: Config) => void run(async () => {
    await api('servers', 'POST', config)
    back()
    await refresh()
  })
  const defaults = session!.defaults
  const [step, setStep] = useState(0)
  const [config, setConfig] = useState(defaults)
  return <>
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

