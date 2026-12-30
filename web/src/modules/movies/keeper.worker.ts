// Writes a film to this device's own files as it arrives, off the page, so
// that nothing of it stays in memory.

type Handle = { write: (b: Uint8Array, o: { at: number }) => number; truncate: (n: number) => void; getSize: () => number; flush: () => void; close: () => void }
type Ask = { name: string; url: string; size: number } // size: what it must have in the end, 0 if that isn't known
export type Said = { got: number; end?: 'here' | 'away' | 'room' | 'refused' }

const say = (s: Said) => postMessage(s)
const FLUSH = 32 << 20

onmessage = async (e: MessageEvent<Ask>) => {
  const { name, url, size } = e.data
  let file: Handle | undefined
  let got = 0
  const end = (how: Said['end']) => {
    try {
      file?.flush()
    } catch {
      // no room even for that
    }
    file?.close()
    say({ got, end: how })
  }
  try {
    const dir = await (await navigator.storage.getDirectory()).getDirectoryHandle('movies', { create: true })
    const h = (await dir.getFileHandle(name, { create: true })) as unknown as { createSyncAccessHandle: () => Promise<Handle> }
    file = await h.createSyncAccessHandle()
  } catch {
    return end('room')
  }
  try {
    // What came before is gone on with, if it is a file as it is.
    got = size ? file.getSize() : 0
    if (got > size) got = 0
    if (size && got === size) return end('here')
    let res: Response
    try {
      res = await fetch(url, { credentials: 'same-origin', headers: got ? { Range: `bytes=${got}-` } : {} })
    } catch {
      return end('away')
    }
    if (res.status === 401 || res.status === 429 || res.status >= 500) return end('away')
    if (!res.ok || !res.body) return end('refused')
    if (got && (res.status !== 206 || !res.headers.get('Content-Range')?.startsWith(`bytes ${got}-`))) got = 0
    file.truncate(got)
    const reader = res.body.getReader()
    let told = 0
    let kept = got
    for (;;) {
      let part: ReadableStreamReadResult<Uint8Array>
      try {
        part = await reader.read()
      } catch {
        return end('away')
      }
      if (part.done) break
      try {
        if (file.write(part.value, { at: got }) !== part.value.length) return end('room')
        got += part.value.length
        if (got - kept > FLUSH) {
          file.flush()
          kept = got
        }
      } catch {
        return end('room')
      }
      if (Date.now() - told > 500) {
        told = Date.now()
        say({ got })
      }
    }
    if (size && got !== size) return end('away')
    end(got ? 'here' : 'refused')
  } catch {
    end('away')
  }
}
