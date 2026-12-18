import { useEffect, useRef, useState } from 'react'
import { Link, Outlet, useLocation } from '@tanstack/react-router'
import { ArrowRight, LogOut, Plus } from 'lucide-react'
import { api } from './api'
import { useApp } from './app'
import { Brand, StatusDot } from './common'
import { sections } from './pages/server'
import { ThemeMenu } from './theme'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupLabel, SidebarHeader, SidebarInset,
  SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarMenuSub, SidebarMenuSubButton, SidebarMenuSubItem, SidebarProvider, SidebarTrigger, useSidebar,
} from '@/components/ui/sidebar'
import { TooltipProvider } from '@/components/ui/tooltip'

function Login() {
  const { busy, error, run, loadSession } = useApp()
  const [password, setPassword] = useState('')
  return <main className="grid min-h-dvh place-items-center bg-sidebar p-4">
    <Card className="w-full max-w-sm">
      <CardHeader>
        <div className="mb-2"><Brand /></div>
        <CardTitle><h1 className="text-xl font-bold">관리자 로그인</h1></CardTitle>
        <CardDescription>서버를 관리하려면 관리자 비밀번호를 입력하세요.</CardDescription>
      </CardHeader>
      <CardContent>
        <form className="grid gap-4" onSubmit={event => {
          event.preventDefault()
          void run(async () => {
            await api('login', 'POST', { password })
            await loadSession()
          }, false)
        }}>
          {error && <Alert variant="destructive" role="alert"><AlertDescription>{error}</AlertDescription></Alert>}
          <div className="grid gap-2">
            <Label htmlFor="password">비밀번호</Label>
            <Input id="password" type="password" autoComplete="current-password" required autoFocus value={password} onChange={event => setPassword(event.target.value)} />
          </div>
          <Button type="submit" size="lg" disabled={busy}>{busy ? '로그인 중…' : '로그인'} <ArrowRight /></Button>
        </form>
      </CardContent>
    </Card>
  </main>
}

function AppSidebar() {
  const { servers, busy, run, expire } = useApp()
  const { pathname } = useLocation()
  const { setOpenMobile } = useSidebar()
  useEffect(() => setOpenMobile(false), [pathname, setOpenMobile])
  return <Sidebar>
    <SidebarHeader>
      <Link to="/" className="rounded-md p-2 text-sidebar-accent-foreground outline-none focus-visible:ring-2 focus-visible:ring-sidebar-ring"><Brand /></Link>
    </SidebarHeader>
    <SidebarContent>
      <SidebarGroup>
        <SidebarGroupLabel>서버</SidebarGroupLabel>
        <SidebarMenu>
          {servers?.map(server => {
            const base = '/servers/' + server.id
            return <SidebarMenuItem key={server.id}>
              <SidebarMenuButton asChild isActive={pathname === base || pathname.startsWith(base + "/")}>
                <Link to="/servers/$id" params={{ id: server.id }}><StatusDot status={server.status} /><span className="truncate">{server.config.name}</span></Link>
              </SidebarMenuButton>
              {(pathname === base || pathname.startsWith(base + '/')) && <SidebarMenuSub>
                {sections.filter(section => !('fabric' in section) || server.config.type === 'FABRIC').map(section => <SidebarMenuSubItem key={section.to}>
                  <SidebarMenuSubButton asChild isActive={pathname === section.to.replace('$id', server.id)}>
                    <Link to={section.to} params={{ id: server.id }}>{section.label}</Link>
                  </SidebarMenuSubButton>
                </SidebarMenuSubItem>)}
              </SidebarMenuSub>}
            </SidebarMenuItem>
          })}
          <SidebarMenuItem>
            <SidebarMenuButton asChild isActive={pathname === '/new'}><Link to="/new"><Plus /> 새 서버</Link></SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarGroup>
    </SidebarContent>
    <SidebarFooter>
      <SidebarMenu>
        <SidebarMenuItem><ThemeMenu /></SidebarMenuItem>
        <SidebarMenuItem>
          <SidebarMenuButton disabled={busy} onClick={() => void run(async () => {
            await api('logout', 'POST')
            expire()
          })}><LogOut /> 로그아웃</SidebarMenuButton>
        </SidebarMenuItem>
      </SidebarMenu>
    </SidebarFooter>
  </Sidebar>
}

export function Root() {
  const { session, authenticated, loadingSession, error, listError, busy, refresh, loadSession } = useApp()
  const { pathname } = useLocation()
  const main = useRef<HTMLElement>(null)
  useEffect(() => { if (pathname !== '/') main.current?.querySelector('h1')?.focus() }, [pathname])

  if (loadingSession) return <p role="status" className="p-6 text-muted-foreground">세션을 확인하는 중…</p>
  if (!session) return <main className="grid min-h-dvh place-items-center gap-3 p-4">
    <Alert variant="destructive" role="alert" className="max-w-sm"><AlertDescription>{error}</AlertDescription></Alert>
    <Button onClick={() => void loadSession()}>다시 시도</Button>
  </main>
  if (!authenticated) return <Login />

  return <TooltipProvider>
    <SidebarProvider>
      <AppSidebar />
      <SidebarInset ref={main}>
        <header className="flex h-12 items-center border-b px-3 md:hidden">
          <SidebarTrigger aria-label="메뉴 열기" />
          <span className="ml-2"><Brand /></span>
        </header>
        <div className="mx-auto grid w-full max-w-5xl gap-4 p-4 md:p-8">
          {error && <Alert variant="destructive" role="alert"><AlertDescription>{error}</AlertDescription></Alert>}
          {listError && <Alert variant="destructive" role="alert">
            <AlertDescription className="flex flex-wrap items-center gap-2">{listError}
              <Button variant="outline" size="sm" disabled={busy} onClick={() => void refresh()}>다시 시도</Button>
            </AlertDescription>
          </Alert>}
          <Outlet />
        </div>
      </SidebarInset>
    </SidebarProvider>
  </TooltipProvider>
}
