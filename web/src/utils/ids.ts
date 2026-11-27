/** A message's id in its short form, `#9b2e6c1d`: the first group of the uuid, which is enough to tell messages of a run apart. */
export function shortId(id: string): string {
  return `#${id.slice(0, 8)}`
}

/** A key written short, `9b2e6c1d-…-7d4e0f6a9c35`: the first and last groups, enough to match it against the full one beside it. */
export function shortKey(key: string): string {
  return key.length > 24 ? `${key.slice(0, 8)}-…-${key.slice(-12)}` : key
}
