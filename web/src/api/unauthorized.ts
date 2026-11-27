// The one place a 401 is announced. The client must not import the stores or the
// router (they import the client), so whoever wires the app registers a handler
// here and request() calls it. Keeping it a plain hook also lets tests run the
// client with no router at all.
type Handler = () => void

let handler: Handler | null = null

/** Registers what to do when a signed-in session turns out to be gone. null removes it. */
export function setUnauthorizedHandler(fn: Handler | null): void {
  handler = fn
}

export function notifyUnauthorized(): void {
  handler?.()
}
