import { describe, expect, it } from 'vitest'
import { initials } from './initials'

describe('initials', () => {
  it.each([
    ['Elif K.', 'EK'],
    ['  elif   kaya ', 'EK'],
    ['Mary Jane Watson', 'MW'],
    ['Gülşahnur', 'G'],
    ['Çağla Şen', 'ÇŞ'],
    ['😀 Bob', '😀B'],
    ['', ''],
  ])('%j gives %j', (name, want) => {
    expect(initials(name)).toBe(want)
  })
})
