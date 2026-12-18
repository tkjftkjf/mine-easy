import { createHashHistory, createRootRoute, createRoute, createRouter } from '@tanstack/react-router'
import { Root } from './layout'
import { CreatePage } from './pages/create'
import { BackupsPage, ModsPage, OverviewPage, ServerLayout, SettingsPage } from './pages/server'
import { ServersPage } from './pages/servers'

const rootRoute = createRootRoute({ component: Root })
const serverRoute = createRoute({ getParentRoute: () => rootRoute, path: '/servers/$id', component: ServerLayout })
const routeTree = rootRoute.addChildren([
  createRoute({ getParentRoute: () => rootRoute, path: '/', component: ServersPage }),
  createRoute({ getParentRoute: () => rootRoute, path: '/new', component: CreatePage }),
  serverRoute.addChildren([
    createRoute({ getParentRoute: () => serverRoute, path: '/', component: OverviewPage }),
    createRoute({ getParentRoute: () => serverRoute, path: 'settings', component: SettingsPage }),
    createRoute({ getParentRoute: () => serverRoute, path: 'mods', component: ModsPage }),
    createRoute({ getParentRoute: () => serverRoute, path: 'backups', component: BackupsPage }),
  ]),
])

// Hash history: the Go server serves web/dist as plain static files with no SPA fallback.
export const router = createRouter({ routeTree, history: createHashHistory() })

declare module '@tanstack/react-router' {
  interface Register { router: typeof router }
}
