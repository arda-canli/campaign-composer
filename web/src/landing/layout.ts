// Which way the story runs, from the browser: pinned and scrubbed, stacked, or settled. As in the
// mock, the pinned stage needs room (960 x 620) and no request for reduced motion; reduced motion
// shows every scene finished. Both are watched, because a window is resized and the OS setting
// is changed while a page is open.
import { computed, onBeforeUnmount, ref, type ComputedRef, type Ref } from 'vue'
import { reduced } from '@/motion'

const BIG = '(min-width: 960px) and (min-height: 620px)'
const REDUCE = '(prefers-reduced-motion: reduce)'

export function useLayout(): { cine: ComputedRef<boolean>; settled: Ref<boolean> } {
  const query = (q: string): MediaQueryList | null => (typeof window !== 'undefined' && typeof window.matchMedia === 'function' ? window.matchMedia(q) : null)
  const bigMq = query(BIG)
  const reduceMq = query(REDUCE)
  const big = ref(!!bigMq?.matches)
  // `reduced()` also honours data-dp-reduced on <html>, which the galleries use to preview it.
  const settled = ref(reduced())
  const onBig = (e: MediaQueryListEvent): void => void (big.value = e.matches)
  const onReduce = (): void => void (settled.value = reduced())
  bigMq?.addEventListener('change', onBig)
  reduceMq?.addEventListener('change', onReduce)
  onBeforeUnmount(() => {
    bigMq?.removeEventListener('change', onBig)
    reduceMq?.removeEventListener('change', onReduce)
  })
  return { cine: computed(() => big.value && !settled.value), settled }
}
