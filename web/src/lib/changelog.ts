// Which releases there are (CHANGELOG.md's headings, newest first) and which
// this browser was shown. Their notes are in releases.ts.

export const versions: string[] = __VERSIONS__

export const latest = versions[0] ?? ''

// "1.0.0+4944b61" → [1, 0, 0]
function parts(v: string) {
  return v.split('+')[0].split('.').map((n) => parseInt(n, 10) || 0)
}

export function newer(a: string, b: string) {
  const x = parts(a),
    y = parts(b)
  for (let i = 0; i < 3; i++) if ((x[i] ?? 0) !== (y[i] ?? 0)) return (x[i] ?? 0) > (y[i] ?? 0)
  return false
}

const SEEN = 'browsy.seenVersion'

// Releases newer than the last one this browser was shown.
export function unseen(): string[] {
  const seen = localStorage.getItem(SEEN)
  if (!seen) {
    // A browser new to Browsy: nothing was updated from where it stands.
    if (latest) localStorage.setItem(SEEN, latest)
    return []
  }
  return versions.filter((v) => newer(v, seen))
}

export function markSeen() {
  if (latest) localStorage.setItem(SEEN, latest)
  window.dispatchEvent(new Event('browsy-seen-version'))
}
