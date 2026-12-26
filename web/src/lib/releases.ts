import raw from '../../../CHANGELOG.md?raw'

// The release history (CHANGELOG.md at the top of the repository), built into
// the app. Each "## [1.2.3] - 2026-12-05" heading starts a release. Only the
// What's new page imports this; everything else needs just the versions
// (changelog.ts).

export type Release = { version: string; date: string; notes: string }

export const releases: Release[] = raw
  .split(/^## /m)
  .slice(1)
  .map((part) => {
    const nl = part.indexOf('\n')
    const head = part.slice(0, nl < 0 ? undefined : nl)
    const m = head.match(/^\[([^\]]+)\](?:\s*-\s*(\S+))?/)
    return m ? { version: m[1], date: m[2] ?? '', notes: nl < 0 ? '' : part.slice(nl + 1).trim() } : null
  })
  .filter((r): r is Release => r !== null)
