import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { api, ApiError, type Config, type Server, type Session } from './api'

export type Action = 'start' | 'stop' | 'restart' | 'cancel'

export function message(failure: unknown) {
  return failure instanceof TypeError ? '서버에 연결할 수 없습니다. 연결을 확인하고 다시 시도하세요.' :
    failure instanceof Error ? failure.message : '요청을 처리할 수 없습니다.'
}

export function hostname(config: Config, domain: string) {
  return domain ? config.subdomain + '.' + domain : config.subdomain
}

function useAppState() {
  const [session, setSession] = useState<Session>()
  const [servers, setServers] = useState<Server[] | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [listError, setListError] = useState('')
  const [editVersion, setEditVersion] = useState(0)
  const [backupRevision, setBackupRevision] = useState(0)
  const [backupProgress, setBackupProgress] = useState(false)
  const [loadingSession, setLoadingSession] = useState(true)
  const [starting, setStarting] = useState<string>()
  const inFlight = useRef(false)
  const listGeneration = useRef(0)
  const authenticated = Boolean(session?.authenticated)

  const expire = useCallback(() => {
    listGeneration.current++
    setSession(current => current && { ...current, authenticated: false })
    setServers(null)
  }, [])

  const backupError = useCallback((failure: unknown) => {
    if (failure instanceof ApiError && failure.status === 401) expire()
    return message(failure)
  }, [expire])

  const refresh = useCallback(async () => {
    const generation = ++listGeneration.current
    try {
      const list = await api<Server[]>('servers')
      if (generation === listGeneration.current) {
        if (!Array.isArray(list)) throw new Error('서버 목록의 형식이 올바르지 않습니다.')
        setServers(list)
        setListError('')
      }
    } catch (failure) {
      if (generation !== listGeneration.current) return
      if (failure instanceof ApiError && failure.status === 401) expire()
      setListError(message(failure))
    }
  }, [expire])

  const loadSession = useCallback(async () => {
    setLoadingSession(true)
    setError('')
    try {
      setSession(await api<Session>('session'))
      return true
    } catch (failure) {
      setError(message(failure))
      return false
    } finally {
      setLoadingSession(false)
    }
  }, [])

  useEffect(() => { void loadSession() }, [loadSession])

  useEffect(() => {
    if (!authenticated || busy) return
    void refresh()
    const interval = window.setInterval(() => {
      if (!inFlight.current) void refresh()
    }, 5000)
    return () => window.clearInterval(interval)
  }, [authenticated, busy, refresh])

  async function run(work: () => Promise<void>, requiresSession = true) {
    if (inFlight.current) return
    inFlight.current = true
    listGeneration.current++
    setBusy(true)
    setError('')
    try {
      await work()
    } catch (failure) {
      if (requiresSession && failure instanceof ApiError && failure.status === 401) expire()
      setError(message(failure))
    } finally {
      inFlight.current = false
      setBusy(false)
    }
  }

  function serverAction(id: string, action: Action) {
    void run(async () => {
      const appliesPending = (action === 'start' || action === 'restart') &&
        Boolean(servers?.find(item => item.id === id)?.pending)
      setBackupProgress(appliesPending)
      if (action === 'start' || action === 'restart') setStarting(id)
      try {
        await api('servers/' + encodeURIComponent(id) + '/' + action, 'POST')
        if (action === 'cancel') setEditVersion(version => version + 1)
      } catch (failure) {
        if (appliesPending && !(failure instanceof ApiError && failure.status === 401)) {
          throw new Error('백업 및 변경 적용에 실패했습니다. ' + message(failure))
        }
        throw failure
      } finally {
        if (appliesPending) setBackupRevision(version => version + 1)
        setBackupProgress(false)
      }
      await refresh()
    }).finally(() => setStarting(undefined))
  }

  // shortcut: the API reports Disabled while the pre-start backup runs, so only this tab knows it is starting; drop once the API exposes operations.
  const shown = servers && starting ? servers.map(server => server.id === starting && server.status === 'Disabled' ? { ...server, status: 'Starting' as const } : server) : servers

  return {
    session, servers: shown, busy, error, setError, listError, loadingSession, authenticated, domain: session?.baseDomain ?? '',
    editVersion, setEditVersion, backupRevision, setBackupRevision, backupProgress, backupError,
    expire, refresh, loadSession, run, serverAction,
  }
}

type AppState = ReturnType<typeof useAppState>
const AppContext = createContext<AppState | null>(null)

export function AppProvider({ children }: { children: ReactNode }) {
  return <AppContext.Provider value={useAppState()}>{children}</AppContext.Provider>
}

export function useApp() {
  const value = useContext(AppContext)
  if (!value) throw new Error('useApp must be used inside AppProvider')
  return value
}
