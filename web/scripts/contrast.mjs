// Checks that every theme's text can be read (4.5 to 1, as WCAG asks) on what
// it lies on, and that no screen goes round the design's own names.
import { readFileSync, readdirSync } from 'node:fs'

const css = readFileSync(new URL('../src/index.css', import.meta.url), 'utf8')
const themes = {}
for (const [, sel, body] of css.matchAll(/^(@theme static|:root\[data-theme=\w+\](?: \.keep-dark)?) \{([\s\S]*?)\}/gm)) {
  const found = Object.fromEntries([...body.matchAll(/--color-([a-z-]+): (#[0-9a-f]{6});/g)].map((m) => [m[1], m[2]]))
  themes[sel] = { ...themes['@theme static'], ...found }
}
const light = (hex) => {
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
const contrast = (a, b) => {
  const [x, y] = [light(a), light(b)].sort((p, q) => q - p)
  return (x + 0.05) / (y + 0.05)
}
const wrong = []
const on = { ink: 'ground raised lift edge wash good-wash warn-wash bad-wash', soft: 'ground raised lift wash', faint: 'ground raised lift', accent: 'ground raised lift wash', good: 'ground raised good-wash', warn: 'ground raised warn-wash', bad: 'ground raised lift bad-wash' }
for (const [name, t] of Object.entries(themes)) {
  const check = (text, a, back, b) => contrast(a, b) < 4.5 && wrong.push(`${name}: ${text} on ${back} is ${contrast(a, b).toFixed(2)}`)
  for (const [text, backs] of Object.entries(on)) for (const back of backs.split(' ')) check(text, t[text], back, t[back])
  for (const back of ['main', 'good-main', 'bad-main']) check('white', '#ffffff', back, t[back])
}
if (Object.keys(themes).length !== 10) wrong.push(`expected 10 lists of colours, found ${Object.keys(themes).length}`)

const src = new URL('../src/', import.meta.url)
for (const f of readdirSync(src, { recursive: true })) {
  if (!/\.tsx?$/.test(f)) continue
  readFileSync(new URL(f, src), 'utf8')
    .split('\n')
    .forEach((l, i) => {
      const odd = l.match(/(?<![\w-])(?:(?:bg|text|border|ring|fill|stroke|divide|accent)-(?:slate|gray|zinc|sky)-\d+|text-(?:xs|sm)|text-\[\d+px\]|rounded-(?:sm|md|lg|xl|2xl))(?![\w-])/)
      if (odd && !f.endsWith('lib/tags.ts')) wrong.push(`src/${f}:${i + 1}: ${odd[0]} isn't one of the design's names (src/index.css)`)
    })
}
if (wrong.length) {
  console.error(wrong.join('\n'))
  process.exit(1)
}
console.log(`design: ${Object.keys(themes).length} lists of colours can be read`)
