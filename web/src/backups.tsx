import { useEffect, useState } from 'react'
import { Archive, Plus, RotateCcw, Trash2, TriangleAlert } from 'lucide-react'
import { api, type Backup } from './api'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from '@/components/ui/dialog'

type Operation = 'create' | 'restore' | 'delete'
type Confirmation = { operation: 'restore' | 'delete'; backup: Backup }

const operationLabels: Record<Operation, string> = {
  create: '백업 만들기',
  restore: '백업 복원',
  delete: '백업 삭제',
}

const dateFormat = new Intl.DateTimeFormat('ko-KR', { dateStyle: 'medium', timeStyle: 'short' })

export function Backups({ id, busy, revision, onError, run }: {
  id: string
  busy: boolean
  revision: number
  onError: (failure: unknown) => string
  run: (work: () => Promise<void>, resetEdits: boolean) => Promise<void>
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
    }, operation === 'restore')
  }

  const restoring = confirmation?.operation === 'restore'
  return <section className="panel backup-panel" aria-labelledby="backup-heading">
    <div className="section-heading">
      <div className="server-info">
        <div className="tile"><Archive aria-hidden="true" /></div>
        <div><h2 id="backup-heading">월드 백업</h2>
          <p className="muted">월드와 플레이어 데이터를 보관하고 복원할 수 있습니다.</p></div>
      </div>
      <Button disabled={busy} onClick={() => execute('create')}><Plus /> 백업 만들기</Button>
    </div>
    <p className="notice">백업을 만들거나 복원하는 동안 실행 중인 서버가 잠시 중지되어 플레이어의 접속이 끊깁니다.</p>
    {progress && <p className="notice" role="status">{operationLabels[progress]} 진행 중입니다. 작업이 끝날 때까지 기다려 주세요.</p>}
    {success && <p className="notice" role="status">{success}</p>}
    {operationError && <p className="notice error" role="alert">{operationError}</p>}
    {listError && <div className="notice error backup-row" role="alert">
      <span>백업 목록을 불러오지 못했습니다. {listError}</span>
      <Button variant="outline" disabled={busy} onClick={() => setReload(value => value + 1)}>다시 시도</Button>
    </div>}
    {!listError && backups === null && <p className="muted" role="status">백업 목록을 불러오는 중…</p>}
    {backups?.length === 0 && <p className="backup-empty muted">아직 저장된 백업이 없습니다.</p>}
    {!!backups?.length && <ul className="backup-list">
      {backups.map(backup => <li key={backup.id} className="backup-row">
        <div className="backup-label">
          <time dateTime={backup.createdAt}>{dateFormat.format(new Date(backup.createdAt))}</time>
          <span className="badge">{backup.automatic ? '자동' : '수동'}</span>
        </div>
        <div className="actions">
          <Button variant="outline" disabled={busy} onClick={() => setConfirmation({ operation: 'restore', backup })}><RotateCcw /> 복원</Button>
          <Button variant="destructive" disabled={busy} onClick={() => setConfirmation({ operation: 'delete', backup })}><Trash2 /> 삭제</Button>
        </div>
      </li>)}
    </ul>}
    <Dialog open={Boolean(confirmation)} onOpenChange={open => { if (!open) setConfirmation(undefined) }}>
      {confirmation && <DialogContent>
        <div className="tile danger-tile"><TriangleAlert aria-hidden="true" /></div>
        <DialogTitle>{restoring ? '이 백업을 복원할까요?' : '이 백업을 삭제할까요?'}</DialogTitle>
        <DialogDescription className="muted">
          {dateFormat.format(new Date(confirmation.backup.createdAt))}에 만든 백업입니다. {restoring
            ? '현재 월드와 플레이어 데이터가 백업 시점으로 돌아갑니다. 백업 이후 변경 내용이 사라지고, 실행 중인 서버는 잠시 중지됩니다.'
            : '선택한 백업을 영구 삭제합니다. 삭제를 되돌릴 수 없습니다.'}
        </DialogDescription>
        <div className="form-actions">
          <DialogClose asChild><Button variant="outline">취소</Button></DialogClose>
          <Button variant="destructive" disabled={busy} onClick={() => execute(confirmation.operation, confirmation.backup)}>
            {restoring ? '백업으로 복원' : '백업 영구 삭제'}
          </Button>
        </div>
      </DialogContent>}
    </Dialog>
  </section>
}
