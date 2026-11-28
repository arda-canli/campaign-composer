// LN1: a tape can show a known variable's value, marked, instead of its token (opt-in `names`).
import { describe, expect, it } from 'vitest'
import { useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpTape from './DpTape.vue'

useFrameClock()
const mountDs = useMounts()
const tape = (props: Record<string, unknown> = {}) =>
  mountDs(DpTape, { props: { mode: 'replay', text: 'Selam {{first_name}}, {{city}} {{first_name}}', vars: { first_name: 'Elif' }, channel: 'sms', lang: 'tr', ...props } })

describe('DpTape names (LN1)', () => {
  it('by default shows the tokens and no mark', () => {
    const w = tape()
    expect(w.findAll('mark')).toHaveLength(0)
    expect(w.text()).toContain('{{first_name}}')
  })

  it('with names, shows the value inside a mark and no token for it', () => {
    const w = tape({ names: true })
    const marks = w.findAll('mark.dp-name')
    expect(marks.map((x) => x.text())).toEqual(['Elif', 'Elif'])
    expect(w.text()).not.toContain('{{first_name}}')
  })

  it('with names, an unknown variable is still its token, unmarked', () => {
    const w = tape({ names: true })
    expect(w.text()).toContain('{{city}}')
    expect(w.findAll('mark')).toHaveLength(2)
  })

  it('with names, a variable with no value stays its token', () => {
    const w = tape({ names: true, vars: {} })
    expect(w.findAll('mark')).toHaveLength(0)
    expect(w.text()).toContain('{{first_name}}')
  })

  it('the mark holds a text node only', () => {
    const w = tape({ names: true })
    const m = w.get('mark.dp-name').element
    expect(m.childNodes).toHaveLength(1)
    expect(m.firstChild!.nodeType).toBe(Node.TEXT_NODE)
  })
})
