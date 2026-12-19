import { useState } from 'react'
import { FileCode2, LoaderCircle, Settings2 } from 'lucide-react'
import { api, type Server } from './api'
import { useApp } from './app'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'

type ModFile = { path: string; revision: string; content: string }

export function ModFiles({ server }: { server: Server }) {
  const { busy, run, refresh } = useApp()
  const [open, setOpen] = useState(false)
  const [files, setFiles] = useState<string[]>([])
  const [file, setFile] = useState<ModFile>()
  const [draft, setDraft] = useState('')
  const [loading, setLoading] = useState('')
  const [saved, setSaved] = useState('')
  const pending = server.pendingFiles ?? []
  const [error, setError] = useState('')
  const url = 'servers/' + encodeURIComponent(server.id) + '/mod-files'
  const editable = (server.status === 'Running' || server.status === 'Disabled') && (server.pending ?? server.config).type === 'FABRIC'
  const dirty = !!file && draft !== file.content
  const bytes = new TextEncoder().encode(draft).length
  const locked = busy || !!loading
  const discard = () => !dirty || window.confirm('저장하지 않은 변경을 버릴까요?')

  async function load(path?: string) {
    if (locked || !discard()) return
    setError('')
    setSaved('')
    setLoading(path ?? '파일 목록')
    try {
      if (!path) {
        setFiles(await api<string[]>(url))
      } else {
        const next = await api<ModFile>(url + '?path=' + encodeURIComponent(path))
        setFile(next)
        setDraft(next.content)
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : '설정 파일을 읽을 수 없습니다.')
    } finally {
      setLoading('')
    }
  }

  function save() {
    if (!file || !dirty || locked || !editable) return
    setError('')
    void run(async () => {
      try {
        await api(url, 'PUT', { ...file, content: draft })
      } catch (e) {
        setError(e instanceof Error ? e.message : '저장하지 못했습니다.')
        return
      }
      setFile(undefined)
      setSaved(file.path)
      await refresh()
    })
  }

  return <Card>
    <CardHeader>
      <CardTitle><h3>모드 설정 파일</h3></CardTitle>
      <CardDescription>{pending.length ? '적용 대기 ' + pending.length + '개 · ' + pending.join(', ') : '서버를 한 번 실행하면 모드가 생성한 설정 파일을 편집할 수 있습니다.'}</CardDescription>
      <CardAction>
        <Dialog open={open} onOpenChange={next => {
          if (busy || (!next && !discard())) return
          setOpen(next)
          setFile(undefined)
          setFiles([])
          if (next) void load()
        }}>
          <DialogTrigger asChild><Button variant="outline" size="sm" disabled={!editable || locked}><Settings2 /> 파일 편집</Button></DialogTrigger>
          <DialogContent className="max-h-[92dvh] overflow-y-auto sm:max-w-4xl">
            <DialogHeader>
              <DialogTitle>모드 설정 파일</DialogTitle>
              <DialogDescription>여러 파일을 차례로 저장할 수 있습니다. 직접 {server.status === 'Disabled' ? '변경 적용 후 시작' : '변경 적용 후 재시작'}을 누르면 백업 후 한 번에 적용됩니다.</DialogDescription>
            </DialogHeader>
            <div className="grid min-w-0 gap-3 sm:grid-cols-[minmax(0,14rem)_minmax(0,1fr)]">
              <nav className="flex max-h-32 flex-col gap-1 overflow-auto rounded-lg border p-1 sm:max-h-[55dvh]" aria-label="설정 파일">
                {files.map(name => <button key={name} type="button" aria-pressed={file?.path === name}
                  disabled={locked}
                  onClick={() => void load(name)}
                  className="flex items-center gap-2 rounded-md px-2 py-2 text-left text-xs hover:bg-muted aria-pressed:bg-accent disabled:opacity-50">
                  <FileCode2 className="size-4 shrink-0"/><span className="break-all">{name}{pending.includes(name) && ' · 대기'}</span>
                </button>)}
                {!files.length && !loading && !error && <p className="p-3 text-muted-foreground">편집할 설정 파일이 없습니다.</p>}
              </nav>
              <div className="grid min-w-0 gap-2">
                {loading ? <p role="status" className="flex min-h-44 items-center justify-center gap-2"><LoaderCircle className="size-4 animate-spin"/>{loading} 불러오는 중…</p> :
                  file ? <>
                    <label htmlFor="mod-content" className="break-all font-mono text-xs">config/{file.path}{dirty && ' *'}</label>
                    <textarea id="mod-content" spellCheck={false} autoCapitalize="off" autoCorrect="off" wrap="off"
                      className="h-[45dvh] w-full resize-y rounded-md border bg-muted/40 p-3 font-mono text-xs leading-5 [tab-size:2] focus-visible:ring-2 focus-visible:ring-ring"
                      disabled={busy || !editable} value={draft} onChange={e => setDraft(e.target.value)} />
                    <div className="flex justify-between text-xs text-muted-foreground">
                      <span>{/\.ya?ml$|\.json$/.test(file.path) ? '저장할 때 문법을 검사합니다.' : '문법은 직접 확인해 주세요.'}</span>
                      <span className={bytes > 24576 ? 'text-destructive' : ''}>{(bytes / 1024).toFixed(1)} / 24 KiB</span>
                    </div>
                  </> : <p className="grid min-h-44 place-items-center rounded-lg border border-dashed text-muted-foreground"><span role="status" className="break-all p-4 text-center">{saved ? saved + ' 저장 완료 · 다른 파일을 선택하거나 창을 닫으세요.' : '편집할 파일을 선택하세요.'}</span></p>}
              </div>
            </div>
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
            <DialogFooter>
              <Button variant="outline" disabled={busy} onClick={() => { if (discard()) { setFile(undefined); setOpen(false) } }}>닫기</Button>
              <Button variant="outline" disabled={!dirty || locked} onClick={() => { setDraft(file!.content); setError('') }}>되돌리기</Button>
              <Button disabled={!dirty || locked || !editable || bytes > 24576} onClick={save}>적용 대기로 저장</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </CardAction>
    </CardHeader>
  </Card>
}
