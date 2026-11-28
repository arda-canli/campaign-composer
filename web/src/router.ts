import type { Pinia } from 'pinia'
import { createRouter, type RouterHistory } from 'vue-router'
import AppShell from '@/components/AppShell.vue'
import { useSessionStore } from '@/stores/session'

declare module 'vue-router' {
  interface RouteMeta {
    /** Shown in the document title and the last breadcrumb. */
    title?: string
    /** Which rail item is current: the create flow keeps "New campaign" lit, the rest of a campaign's life keeps "Campaigns". */
    section?: 'campaigns' | 'new' | 'system'
    requiresAuth?: boolean
  }
}

// Views are lazy so each screen (and later three.js on the landing) is its own chunk.
export function createAppRouter(opts: { history: RouterHistory; pinia?: Pinia }) {
  const router = createRouter({
    history: opts.history,
    scrollBehavior: () => ({ top: 0 }),
    routes: [
      { path: '/', name: 'landing', component: () => import('@/views/Landing.vue'), meta: { title: 'Composer' } },
      { path: '/signin', name: 'signin', component: () => import('@/views/SignIn.vue'), meta: { title: 'Sign in' } },
      {
        // Every product screen lives in the shell and needs a session.
        path: '/app',
        component: AppShell,
        meta: { requiresAuth: true },
        children: [
          { path: '', name: 'campaigns', component: () => import('@/views/Campaigns.vue'), meta: { title: 'Campaigns', section: 'campaigns' } },
          { path: 'new', name: 'new', component: () => import('@/views/Compose.vue'), meta: { title: 'New campaign', section: 'new' } },
          { path: 'c/:id/compose', name: 'compose', component: () => import('@/views/Compose.vue'), meta: { title: 'Compose', section: 'new' } },
          { path: 'c/:id/review', name: 'review', component: () => import('@/views/Review.vue'), meta: { title: 'Review', section: 'new' } },
          { path: 'c/:id/approve', name: 'approve', component: () => import('@/views/Approve.vue'), meta: { title: 'Approve', section: 'new' } },
          { path: 'c/:id/live', name: 'live', component: () => import('@/views/Live.vue'), meta: { title: 'Live send', section: 'campaigns' } },
          { path: 'c/:id/m/:mid', name: 'message', component: () => import('@/views/MessageInspector.vue'), meta: { title: 'Message', section: 'campaigns' } },
          { path: 'c/:id/report', name: 'report', component: () => import('@/views/Report.vue'), meta: { title: 'Report', section: 'campaigns' } },
          { path: 'system', name: 'system', component: () => import('@/views/System.vue'), meta: { title: 'Health', section: 'system' } },
          // The component gallery is a reviewer's tool. Vite replaces import.meta.env.DEV with false in a
          // production build, which drops this branch and the dynamic import, so there is no route and
          // no chunk for it (scripts/check-no-gallery.mjs checks the build output).
          ...(import.meta.env.DEV
            ? [{ path: 'dev/gallery', name: 'gallery', component: () => import('@/views/dev/Gallery.vue'), meta: { title: 'Gallery' } }]
            : []),
        ],
      },
      { path: '/:pathMatch(.*)*', name: 'notfound', component: () => import('@/views/NotFound.vue'), meta: { title: 'Not found' } },
    ],
  })

  // The first visit to anything under /app asks the server who is signed in;
  // after that the store knows, so moving around costs no request.
  router.beforeEach(async (to) => {
    if (!to.matched.some((r) => r.meta.requiresAuth)) return true
    const session = useSessionStore(opts.pinia)
    if (session.status === 'unknown' || session.status === 'checking') await session.whoami()
    if (session.user) return true
    return { name: 'signin', query: { next: to.fullPath } }
  })

  router.afterEach((to) => {
    const title = to.meta.title
    document.title = title && title !== 'Composer' ? `${title} · Composer` : 'Composer'
  })

  return router
}
