import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ArrowLeft, ArrowRight, Check } from 'lucide-react'
import { api } from '../api'
import { hostname, useApp } from '../app'
import { groups, Settings, Summary } from '../settings'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { cn } from '@/lib/utils'

const steps = [...groups.map(group => group.title), '확인']

export function CreatePage() {
  const { session, domain, busy, run, refresh } = useApp()
  const navigate = useNavigate()
  const [step, setStep] = useState(0)
  const [config, setConfig] = useState(session!.defaults)
  const review = step === groups.length

  return <>
    <div>
      <h1 tabIndex={-1} className="text-2xl font-bold tracking-tight outline-none">새 서버</h1>
      <p className="text-sm text-muted-foreground">기본 설정부터 게임과 리소스 설정까지 순서대로 입력하세요.</p>
    </div>
    <ol aria-label="서버 생성 단계" className="grid grid-cols-4 gap-2">
      {steps.map((title, index) => <li key={title} aria-current={index === step ? 'step' : undefined} className={cn(
        'flex min-w-0 items-center gap-2 rounded-md border bg-card px-2 py-2 text-xs text-muted-foreground sm:px-3 sm:text-sm',
        index === step && 'border-primary text-foreground font-semibold',
      )}>
        <span className={cn('grid size-5 shrink-0 place-items-center rounded-sm border text-[0.7rem]', index <= step && 'border-primary bg-primary text-primary-foreground')}>
          {index < step ? <Check className="size-3" /> : index + 1}
        </span>
        <span className="truncate">{title}</span>
      </li>)}
    </ol>
    <form className="grid gap-4" onSubmit={event => {
      event.preventDefault()
      if (!review) return setStep(step + 1)
      void run(async () => {
        await api('servers', 'POST', config)
        await navigate({ to: '/' })
        await refresh()
      })
    }}>
      {review ? <Card>
        <CardHeader>
          <CardTitle><h2>설정 확인</h2></CardTitle>
          <CardDescription>접속 주소 <code className="font-mono">{hostname(config, domain)}</code> 로 서버를 만듭니다. 만든 뒤에도 설정 화면에서 바꿀 수 있습니다.</CardDescription>
        </CardHeader>
        <CardContent><Summary config={config} /></CardContent>
      </Card> : <Settings index={step} config={config} domain={domain} disabled={busy}
        update={(key, value) => setConfig(current => ({ ...current, [key]: value }))} />}
      <div className="flex justify-end gap-2">
        <Button variant="outline" disabled={busy} onClick={() => step === 0 ? void navigate({ to: '/' }) : setStep(step - 1)}>
          {step === 0 ? '취소' : <><ArrowLeft /> 이전</>}
        </Button>
        <Button type="submit" disabled={busy}>{busy ? '생성 중…' : review ? '서버 만들기' : '다음'} {!review && <ArrowRight />}</Button>
      </div>
    </form>
  </>
}
