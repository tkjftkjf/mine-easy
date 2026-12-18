import { createHashHistory, createRootRoute, createRoute, createRouter } from '@tanstack/react-router'
import { Root } from './layout'
import { CreatePage } from './pages/create'
import { LogsPage } from './pages/logs'
import { ServerPage } from './pages/server'
import { ServersPage } from './pages/servers'

const rootRoute = createRootRoute({ component: Root })
const routeTree = rootRoute.addChildren([
  createRoute({ getParentRoute: () => rootRoute, path: '/', component: ServersPage }),
  createRoute({ getParentRoute: () => rootRoute, path: '/new', component: CreatePage }),
  createRoute({ getParentRoute: () => rootRoute, path: '/servers/$id', component: ServerPage }),
  createRoute({ getParentRoute: () => rootRoute, path: '/servers/$id/logs', component: LogsPage }),
])

// Hash history: the Go server serves web/dist as plain static files with no SPA fallback.
export const router = createRouter({ routeTree, history: createHashHistory() })

declare module '@tanstack/react-router' {
  interface Register { router: typeof router }
}
