import type { Side } from '../api'

export const fmtSide = (s: Side) => `${s.disk}:${s.path}`

export function compareUrl(type: 'dir' | 'file', a: Side, b?: Side) {
  const p = new URLSearchParams({ type, a: fmtSide(a) })
  if (b) p.set('b', fmtSide(b))
  return `/compare?${p}`
}
