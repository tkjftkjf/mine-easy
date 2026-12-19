export interface Config {
  name: string
  subdomain: string
  type: 'VANILLA' | 'FABRIC'
  version: string
  mode: string
  difficulty: string
  maxPlayers: number
  seed: string
  pvp: boolean
  hardcore: boolean
  viewDistance: number
  simulationDistance: number
  spawnProtection: number
  allowFlight: boolean
  motd: string
  cpu: string
  heap: string
  storage: string
  mods: Mod[] | null
  /** Set by the server; changes whenever the icon does, so it doubles as a cache key. */
  iconHash?: string
}

export interface Mod {
  projectId: string
  versionId: string
  title: string
  versionNumber: string
  pinned: boolean
}

export interface Project {
  id: string
  slug: string
  title: string
  description: string
  iconUrl: string
  serverSide: string
}

export interface Server {
  id: string
  status: 'Running' | 'Starting' | 'Disabled' | 'Failed' | 'Maintenance' | 'Deleting'
  operation?: 'backup' | 'restore' | 'delete' | 'apply'
  config: Config
  pending?: Config
  pendingFiles?: string[]
  error?: string
}

export interface Players {
  whitelistEnabled: boolean
  whitelist: string[]
  ops: string[]
  applied: boolean
  error?: string
}

export interface Backup {
  id: string
  createdAt: string
  automatic: boolean
}

export interface Session {
  authenticated: boolean
  baseDomain: string
  defaults: Config
}

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message)
  }
}

export async function api<T>(path: string, method = 'GET', body?: unknown): Promise<T> {
  const response = await fetch('/api/' + path, {
    method,
    credentials: 'same-origin',
    // Files (icon uploads) go as raw bytes with their own type; everything else is JSON.
    headers: body === undefined ? undefined : { 'Content-Type': body instanceof Blob ? body.type : 'application/json' },
    body: body === undefined ? undefined : body instanceof Blob ? body : JSON.stringify(body),
  })
  const raw = await response.text()
  let data
  try {
    data = raw ? JSON.parse(raw) : undefined
  } catch {
    throw new ApiError('서버 응답을 읽을 수 없습니다.', response.status)
  }
  if (!response.ok) {
    throw new ApiError(data?.error || '요청을 처리할 수 없습니다.', response.status)
  }
  if (method === 'GET' && data == null) {
    throw new ApiError('서버 응답이 비어 있습니다.', response.status)
  }
  return data as T
}
