import { ApiError, ClientCode } from '@/api'

const GENERIC = 'Something went wrong on our side. Try again in a moment.'

/**
 * The sentence a screen shows for a failed call (D-018: never "Error 500"). A problem document's
 * `detail` is written for people, so it is shown as the server wrote it. Two cases have no such
 * sentence and must not leak what they have instead: an answer that was not a problem document
 * (a proxy's HTML 502 carries only the status line) and a failure that is not ours at all.
 */
export function problemText(error: unknown): string {
  if (!(error instanceof ApiError)) return GENERIC
  if (error.code === ClientCode.UnexpectedResponse) return 'The server sent an answer we could not read. Try again in a moment.'
  return error.problem.detail || GENERIC
}
