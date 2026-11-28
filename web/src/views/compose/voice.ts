import type { LlmMode } from '@/api'
import { m } from './messages'

/** Who is writing: the name the screen uses wherever the assistant speaks or is spoken of. */
export type Who = 'Claude' | 'Mock LLM' | 'The assistant'

/** From `/v1/app`: Claude only when the real model is in use, the mock by its own name, and neither before the app has said. */
export function whoOf(mode: LlmMode | null | undefined): Who {
  if (mode === 'anthropic') return 'Claude'
  if (mode === 'demo') return 'Mock LLM'
  return 'The assistant'
}

/** The name to show for whoever is writing. `Who` stays the key the code compares; this is what is read. */
export function whoName(who: Who): string {
  const names = m().who
  return who === 'Claude' ? names.claude : who === 'Mock LLM' ? names.mock : names.assistant
}

/**
 * The backend's sentences about a run ("Claude declined this request.") are written for Claude.
 * When it was the scripted stand-in that ran, they say so instead: nothing on screen may call the
 * mock Claude.
 */
export function inVoice(text: string, who: Who): string {
  return who === 'Claude' ? text : text.replace(/\bClaude\b/g, who)
}
