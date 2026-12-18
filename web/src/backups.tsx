import { useEffect, useState } from 'react'
import { Plus, RotateCcw, Trash2 } from 'lucide-react'
import { api, type Backup } from './api'
import { dateFormat } from './common'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'

type Operation = 'create' | 'restore' | 'delete'
type Confirmation = { operation: 'restore' | 'delete'; backup: Backup }

const operationLabels: Record<Operation, string> = {
  create: '백업 만들기',
  restore: '백업 복원',
  delete: '백업 삭제',
}

export function Backups({ id, busy, revision, onError, run }: {
  id: string
  busy: boolean
  revision: number
  onError: (failure: unknown) => string
  run: (work: () => Promise<void>) => Promise<void>
}) {
  const [backups, setBackups] = useState<Backup[] | null>(null)
  const [listError, setListError] = useState('')
  const [operationError, setOperationError] = useState('')
  const [progress, setProgress] = useState<Operation>()
  const [success, setSuccess] = useState('')
  const [confirmation, setConfirmation] = useState<Confirmation>()
  const [reload, setReload] = useState(0)
  const path = 'servers/' + encodeURIComponent(id) + '/backups'

  useEffect(() => {
    let active = true
    api<Backup[]>(path).then(list => {
      if (!active) return
      setBackups([...list].sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)))
      setListError('')
    }).catch(failure => {
      if (active) setListError(onError(failure))
    })
    return () => { active = false }
  }, [path, revision, reload, onError])

  function execute(operation: Operation, backup?: Backup) {
    void run(async () => {
      setConfirmation(undefined)
      setProgress(operation)
      setOperationError('')
      setSuccess('')
      const itemPath = backup ? path + '/' + encodeURIComponent(backup.id) : path
      try {
        if (operation === 'create') await api<Backup>(path, 'POST')
        if (operation === 'restore') await api(itemPath + '/restore', 'POST')
        if (operation === 'delete') await api(itemPath, 'DELETE')
        setSuccess(operation === 'create' ? '백업을 만들었습니다.' : operation === 'restore' ? '백업을 복원했습니다.' : '백업을 삭제했습니다.')
      } catch (failure) {
        setOperationError(operationLabels[operation] + ' 실패. ' + onError(failure))
        throw failure
      } finally {
        setProgress(undefined)
      }
    })
  }

  const restoring = confirmation?.operation === 'restore'
  return <Card>
    <CardHeader>
      <CardTitle><h3>월드 백업</h3></CardTitle>
      <CardDescription>월드와 플레이어 데이터를 보관하고 복원할 수 있습니다. 백업하거나 복원하는 동안 실행 중인 서버가 잠시 중지되어 플레이어의 접속이 끊깁니다.</CardDescription>
      <CardAction><Button disabled={busy} onClick={() => execute('create')}><Plus /> 백업 만들기</Button></CardAction>
    </CardHeader>
    <CardContent className="grid gap-3">
      {progress && <Alert role="status"><AlertDescription>{operationLabels[progress]} 진행 중입니다. 작업이 끝날 때까지 기다려 주세요.</AlertDescription></Alert>}
      {success && <Alert role="status"><AlertDescription className="text-success">{success}</AlertDescription></Alert>}
      {operationError && <Alert variant="destructive" role="alert"><AlertDescription>{operationError}</AlertDescription></Alert>}
      {listError && <Alert variant="destructive" role="alert">
        <AlertDescription className="flex flex-wrap items-center gap-2">백업 목록을 불러오지 못했습니다. {listError}
          <Button variant="outline" size="sm" disabled={busy} onClick={() => setReload(value => value + 1)}>다시 시도</Button>
        </AlertDescription>
      </Alert>}
      {!listError && backups === null && <p className="text-sm text-muted-foreground" role="status">백업 목록을 불러오는 중…</p>}
      {backups?.length === 0 && <p className="rounded-md border border-dashed p-6 text-center text-sm text-muted-foreground">아직 저장된 백업이 없습니다.</p>}
      {!!backups?.length && <ul className="divide-y border-y">
        {backups.map(backup => <li key={backup.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
          <div className="flex items-center gap-2 text-sm">
            <time dateTime={backup.createdAt}>{dateFormat.format(new Date(backup.createdAt))}</time>
            <Badge variant="secondary">{backup.automatic ? '자동' : '수동'}</Badge>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" disabled={busy} onClick={() => setConfirmation({ operation: 'restore', backup })}><RotateCcw /> 복원</Button>
            <Button variant="destructive" size="sm" disabled={busy} onClick={() => setConfirmation({ operation: 'delete', backup })}><Trash2 /> 삭제</Button>
          </div>
        </li>)}
      </ul>}
    </CardContent>
    <Dialog open={Boolean(confirmation)} onOpenChange={open => { if (!open) setConfirmation(undefined) }}>
      {confirmation && <DialogContent>
        <DialogHeader>
          <DialogTitle>{restoring ? '이 백업을 복원할까요?' : '이 백업을 삭제할까요?'}</DialogTitle>
          <DialogDescription>
            {dateFormat.format(new Date(confirmation.backup.createdAt))}에 만든 백업입니다. {restoring
              ? '현재 월드와 플레이어 데이터가 백업 시점으로 돌아갑니다. 백업 이후 변경 내용이 사라지고, 실행 중인 서버는 잠시 중지됩니다.'
              : '선택한 백업을 영구 삭제합니다. 삭제를 되돌릴 수 없습니다.'}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <DialogClose asChild><Button variant="outline">취소</Button></DialogClose>
          <Button variant="destructive" disabled={busy} onClick={() => execute(confirmation.operation, confirmation.backup)}>
            {restoring ? '백업으로 복원' : '백업 영구 삭제'}
          </Button>
        </DialogFooter>
      </DialogContent>}
    </Dialog>
  </Card>
}
