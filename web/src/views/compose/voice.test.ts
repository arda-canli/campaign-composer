import { describe, expect, it } from 'vitest'
import { inVoice, whoOf } from './voice'

describe('whoOf (FE4 row 9: the mock LLM is never called Claude)', () => {
  it('is Claude only when the server says the real model is in use', () => {
    expect(whoOf('anthropic')).toBe('Claude')
  })

  it('is the Mock LLM in demo mode', () => {
    expect(whoOf('demo')).toBe('Mock LLM')
  })

  it('is neither before the app has said, rather than a guess', () => {
    expect(whoOf(null)).toBe('The assistant')
    expect(whoOf(undefined)).toBe('The assistant')
  })
})

describe('inVoice: the server\'s own sentences, in the name of whoever wrote', () => {
  it('leaves them alone for Claude', () => {
    expect(inVoice('Claude declined this request.', 'Claude')).toBe('Claude declined this request.')
  })

  it('renames Claude in a sentence the system wrote about the mock', () => {
    expect(inVoice('Claude declined this request.', 'Mock LLM')).toBe('Mock LLM declined this request.')
    expect(inVoice("Claude's answer was cut off twice. Try a shorter brief.", 'Mock LLM')).toBe("Mock LLM's answer was cut off twice. Try a shorter brief.")
    expect(inVoice('Claude could not finish. Claude stopped.', 'The assistant')).toBe('The assistant could not finish. The assistant stopped.')
  })

  it('does not touch a word that only contains the name', () => {
    expect(inVoice('Claudette wrote it', 'Mock LLM')).toBe('Claudette wrote it')
  })
})
