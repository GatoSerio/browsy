// Compresses the built app: app.js.br and app.js.gz next to app.js. The
// server (internal/api/static.go) sends the smallest one a browser takes.
import { readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { brotliCompressSync, constants, gzipSync } from 'node:zlib'

const dist = new URL('../dist/', import.meta.url)
let before = 0
let after = 0
for (const name of readdirSync(dist, { recursive: true })) {
  if (!/\.(js|css|html|svg|webmanifest)$/.test(name)) continue
  const file = new URL(name, dist)
  const data = readFileSync(file)
  if (data.length < 1024) continue
  const br = brotliCompressSync(data, { params: { [constants.BROTLI_PARAM_QUALITY]: 11, [constants.BROTLI_PARAM_SIZE_HINT]: data.length } })
  const gz = gzipSync(data, { level: 9 })
  if (br.length < data.length) writeFileSync(new URL(name + '.br', dist), br)
  if (gz.length < data.length) writeFileSync(new URL(name + '.gz', dist), gz)
  before += data.length
  after += br.length
}
console.log(`compressed ${(before / 1024).toFixed(0)} KB to ${(after / 1024).toFixed(0)} KB (brotli)`)
