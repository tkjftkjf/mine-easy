import { useRef, useState } from 'react'
import { ImageUp, Trash2 } from 'lucide-react'
import { api, type Server } from './api'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'

const maxIconBytes = 1 << 20

/** The icon the next start uses: GET /icon serves the pending one first, so the hash follows the same rule. */
export function ServerIcon({ server, className }: { server: Server; className?: string }) {
  const hash = (server.pending ?? server.config).iconHash
  if (!hash) return null
  return <img src={'/api/servers/' + encodeURIComponent(server.id) + '/icon?v=' + encodeURIComponent(hash)} alt=""
    className={cn('size-6 shrink-0 rounded-sm [image-rendering:pixelated]', className)} />
}

export function IconField({ server, disabled, run, refresh }: {
  server: Server
  disabled: boolean
  run: (work: () => Promise<void>) => Promise<void>
  refresh: () => Promise<void>
}) {
  const input = useRef<HTMLInputElement>(null)
  const [error, setError] = useState('')
  const path = 'servers/' + encodeURIComponent(server.id) + '/icon'
  const hasIcon = Boolean((server.pending ?? server.config).iconHash)

  return <div className="grid gap-2 sm:col-span-2">
    <Label htmlFor="server-icon">서버 아이콘</Label>
    <div className="flex flex-wrap items-center gap-3">
      <div className="grid size-16 place-items-center rounded-md border bg-muted text-xs text-muted-foreground">
        {hasIcon ? <ServerIcon server={server} className="size-16" /> : '없음'}
      </div>
      <input ref={input} id="server-icon" type="file" accept="image/png,image/jpeg,image/gif" className="sr-only" disabled={disabled}
        aria-describedby="server-icon-hint"
        onChange={event => {
          const file = event.target.files?.[0]
          event.target.value = ''
          if (!file) return
          if (file.size > maxIconBytes) return setError('1MB 이하의 이미지를 선택하세요.')
          setError('')
          void run(async () => {
            await api(path, 'PUT', file)
            await refresh()
          })
        }} />
      <Button variant="outline" size="sm" disabled={disabled} onClick={() => input.current?.click()}><ImageUp /> 이미지 선택</Button>
      {hasIcon && <Button variant="ghost" size="sm" disabled={disabled} onClick={() => void run(async () => {
        await api(path, 'DELETE')
        await refresh()
      })}><Trash2 /> 제거</Button>}
    </div>
    <p id="server-icon-hint" className="text-xs text-muted-foreground">Minecraft 서버 목록에 보이는 아이콘입니다. PNG·JPEG·GIF, 1MB 이하이며 64×64로 가운데를 잘라 줄입니다. 실행 중이면 재시작할 때 적용됩니다.</p>
    {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
  </div>
}
