import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { counterGSM } from './gsm'

// The review screen counts in the browser and the server validates in Go
// (internal/content AnalyzeSMS). Row 7 of FE2b: they must agree, or the counter could say
// "fits" while the server says "too long". The file is written by the Go test
// (go test ./internal/content -run TestSMSGolden -update), which also fails when it is stale.
interface Golden {
  name: string
  text: string
  chars: number
  encoding: 'GSM-7' | 'UCS-2'
  units: number
  parts: number
}

const golden: Golden[] = JSON.parse(readFileSync(resolve(__dirname, 'testdata/sms-golden.json'), 'utf8'))

describe('counterGSM agrees with the Go AnalyzeSMS on the golden file (FE2b row 7)', () => {
  it('has at least 60 cases, with the boundaries the review screen depends on', () => {
    expect(golden.length).toBeGreaterThanOrEqual(60)
    const lengths = new Set(golden.map((g) => g.chars))
    for (const n of [160, 161, 306, 307, 70, 71]) expect(lengths.has(n), `a case of ${n} characters`).toBe(true)
  })

  it.each(golden.map((g) => [g.name, g] as const))('%s', (_name, g) => {
    const got = counterGSM(g.text)
    expect({ chars: got.chars, encoding: got.encoding, units: got.units, parts: got.parts }).toEqual({
      chars: g.chars,
      encoding: g.encoding,
      units: g.units,
      parts: g.parts,
    })
  })
})
