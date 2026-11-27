// Mounting for the design-system component tests: always attached to the document (ids,
// focus, <dialog> and the motion modules' getElementById all need it), and unmounted after
// each test so a component's cleanup runs the way it does when a screen goes away.
import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach } from 'vitest'
import type { Component } from 'vue'

type MountOptions = NonNullable<Parameters<typeof mount>[1]>

/** Call once per test file, after useFrameClock(): hooks run in reverse, so components unmount first. */
export function useMounts() {
  const live: VueWrapper[] = []
  afterEach(() => {
    for (const w of live.splice(0).reverse()) w.unmount()
  })
  return function mountDs(component: Component, options: MountOptions = {}): VueWrapper {
    const w = mount(component, { attachTo: document.body, ...options }) as VueWrapper
    live.push(w)
    return w
  }
}
