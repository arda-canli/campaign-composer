import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { englishLeftovers } from '@/test/i18n'
import { CanvasRecorder } from '@/test/motionDom'
import { useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpConstellation from './DpConstellation.vue'
import DpConveyor from './DpConveyor.vue'
import DpDie from './DpDie.vue'
import DpDieSet from './DpDieSet.vue'
import DpDrawer from './DpDrawer.vue'
import DpMail from './DpMail.vue'
import DpPhone from './DpPhone.vue'
import DpRoutingSlip from './DpRoutingSlip.vue'
import DpSignature from './DpSignature.vue'
import DpSmsCounter from './DpSmsCounter.vue'
import DpStatusPill from './DpStatusPill.vue'
import DpTape from './DpTape.vue'
import DpVar from './DpVar.vue'

useFrameClock()
const mountDs = useMounts()
beforeEach(() => {
  setLocale('tr')
  CanvasRecorder.install()
  new CanvasRecorder().attachWhen((c) => c.classList.contains('dp-constellation__canvas'), 800, 500).activate()
})

const all = (w: ReturnType<typeof mountDs>) => [w.text(), ...w.findAll('[aria-label]').map((e) => e.attributes('aria-label')), ...w.findAll('[title]').map((e) => e.attributes('title'))].join(' ')

describe('the design-system components in Turkish', () => {
  it('the SMS counter labels, the UCS-2 reason and the over-limit alert', () => {
    const w = mountDs(DpSmsCounter, { props: { text: 'ışık çok güzel '.repeat(14), limit: 160 } })
    expect(w.findAll('dt').map((d) => d.text())).toEqual(['Karakter', 'Kodlama', 'Parça', 'Birim', 'GSM-7 dışı'])
    expect(w.get('.app-sms-counter__why').text()).toContain('UCS-2 kodlaması gerekiyor')
    expect(w.get('[role="alert"]').text()).toBe('160 karakterlik üst sınır aşıldı. Onaylamadan önce metni kısaltın.')
    expect(w.findAll('.dp-sr').map((e) => e.text())).toContainEqual(expect.stringMatching(/^\d+ karakter$/))
    expect(englishLeftovers(w.text())).toEqual([])
  })

  it('the SMS counter says "yok" when nothing forces UCS-2', () => {
    const w = mountDs(DpSmsCounter, { props: { text: 'Merhaba' } })
    expect(w.findAll('dd').at(-1)!.text()).toBe('yok')
    expect(w.text()).toContain('7 septet')
  })

  it('the phone and the mail', () => {
    const phone = mountDs(DpPhone, { props: { text: 'Selam {{first_name}}', vars: { first_name: 'Elif' } } })
    expect(phone.text()).toContain('Kısa mesaj · bugün')
    expect(phone.text()).toContain('Bugün 14:02')
    expect(phone.text()).toContain('GSM-7 · 1 parça')
    expect(englishLeftovers(phone.text())).toEqual([])
    const mail = mountDs(DpMail, { props: { subject: 'Konu', body: 'Gövde', to: 'e***@example.com' } })
    expect(mail.text()).toContain('Gelen kutusu')
    expect(mail.text()).toContain('kime')
    expect(englishLeftovers(mail.text())).toEqual([])
  })

  it('the drawer closes with a Turkish label', () => {
    const w = mountDs(DpDrawer, { props: { title: 'Ayrıntı', open: false }, slots: { default: 'x' } })
    expect(w.get('[data-dp-close]').attributes('aria-label')).toBe('Kapat')
    expect(w.find('.dp-drawer__foot').text()).toBe('Kapat')
  })

  it('the status pill words the state and shows an unknown one as sent', () => {
    expect(mountDs(DpStatusPill, { props: { status: 'completed' } }).text()).toBe('tamamlandı')
    expect(mountDs(DpStatusPill, { props: { status: 'undelivered', kind: 'message' } }).text()).toBe('teslim edilemedi')
    expect(mountDs(DpStatusPill, { props: { status: 'weird' } }).text()).toBe('weird')
  })

  it('the conveyor, the constellation, the slip, the dies, the signature, the variable and the tape', () => {
    const conveyor = mountDs(DpConveyor, { props: { channel: 'email', total: 100, sent: 40 } })
    expect(conveyor.find('.dp-conveyor__slot b').text()).toBe('E-posta')
    expect(conveyor.text()).toContain('işlendi')
    expect(englishLeftovers(conveyor.text())).toEqual([])

    const sky = mountDs(DpConstellation, { props: { total: 1284, sms: 1102, email: 968, both: 786, population: 5000, drift: false } })
    expect(sky.text()).toContain('kişi eşleşiyor')
    expect(sky.text()).toContain('toplam 5.000 müşteri')
    expect(sky.text()).toContain('Yalnızca SMS')
    expect(sky.text()).toContain('Kitle dışı')
    expect(englishLeftovers(sky.text())).toEqual([])

    const slip = mountDs(DpRoutingSlip, { props: { steps: [] } })
    expect(slip.get('.dp-slip__head').text()).toBe('Yönlendirme fişi')
    expect(slip.get('ol').attributes('aria-label')).toBe("Claude'un araç çağrıları")

    const dies = mountDs(DpDieSet, { props: { chips: [{ key: 'a', label: 'şehir: İstanbul' }] } })
    expect(dies.get('ul').attributes('aria-label')).toBe('Segment kuralı')
    expect(dies.get('.dp-chip__x').attributes('aria-label')).toBe('Kuralı kaldır: şehir: İstanbul')
    const locked = mountDs(DpDie, { props: { label: 'x', system: true, index: 0 } })
    expect(all(locked)).toContain('x (kilitli: sistem ekledi)')

    expect(mountDs(DpSignature, { props: { name: 'Elif K.' } }).attributes('aria-label')).toBe('İmza: Elif K.')
    expect(mountDs(DpVar, { props: { name: 'nope' } }).attributes('title')).toBe('Bilinmeyen değişken: sunucu kabul etmez')

    const tape = mountDs(DpTape, { props: { text: 'Merhaba', head: 'SMS · taslak 1', label: 'Konu', final: true } })
    expect(tape.get('.dp-receipt__head').attributes('lang')).toBe('tr')
    expect(tape.get('.dp-receipt__cut').text()).toBe('kes')
  })
})

describe('the tape slot in Turkish', () => {
  it('names the email channel "E-posta" (SMS stays SMS)', () => {
    const email = mountDs(DpTape, { props: { text: 'Merhaba', channel: 'email', final: true } })
    expect(email.find('.dp-slot').text()).toBe('E-posta')
    const sms = mountDs(DpTape, { props: { text: 'Merhaba', channel: 'sms', final: true } })
    expect(sms.find('.dp-slot').text()).toBe('SMS')
  })
})
