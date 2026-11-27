// A router with the app's route names and empty pages, so a screen mounted on its own can link
// and navigate without pulling in the other screens or the shell.
import { createMemoryHistory, createRouter } from 'vue-router'

const Page = { template: '<div />' }

export function testRouter(initial = '/app') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Page },
      { path: '/app/new', name: 'new', component: Page },
      { path: '/app/c/:id/compose', name: 'compose', component: Page },
      { path: '/app/c/:id/review', name: 'review', component: Page },
      { path: '/app/c/:id/live', name: 'live', component: Page },
      { path: '/app/c/:id/report', name: 'report', component: Page },
      { path: '/app/system', name: 'system', component: Page },
    ],
  })
  void router.push(initial)
  return router
}
