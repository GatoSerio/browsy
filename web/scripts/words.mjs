// Checks the words of the app (npm run lint, and before a build):
//  - text shown to people goes through tr() and its kin (src/lib/i18n.ts);
//  - the languages in src/languages have the same {names} and <tags> as the
//    English, and nothing that is no longer used. What one lacks is only said:
//    it is shown in English.
//
//   node scripts/words.mjs           check
//   node scripts/words.mjs missing   print what each language lacks, as JSON
//   node scripts/words.mjs tidy      sort the lists and take out what isn't used
//
// What the server says is looked up too (trServer): its messages are kept in
// src/languages/server.json, in English.
import { readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { parseSync } from 'vite'

const SRC = new URL('../src/', import.meta.url)
const LANGS = new URL('languages/', SRC)
const SHOWN = new Set(['title', 'label', 'aria-label', 'placeholder', 'alt', 'hint', 'reason', 'heading', 'empty', 'confirm', 'message'])
const FINE = /^(Browsy|Kobo|OpenStreetMap|Google Maps|Audible|Wikipedia|LISTENBRAINZ|ListenBrainz|ISBN|or ISBN|TMDB|Trakt|Letterboxd|OpenSubtitles|· This product uses TMDB.*|CPU|MB|GB|KB|px|ms|kg|g|A|B|Aa|Mbps|https?:.*|.*@.*\..*|abcdef.*|ABCDEF.*|ABCD-.*|\W*)$/

const keys = new Map() // English → { where, forms }
const bad = []

for (const file of readdirSync(SRC, { recursive: true }).sort()) {
  if (!/\.tsx?$/.test(file) || file.endsWith('.d.ts') || file.endsWith('i18n.ts')) continue
  const text = readFileSync(new URL(file, SRC), 'utf8')
  const { program, errors } = parseSync(file, text, { lang: file.endsWith('x') ? 'tsx' : 'ts' })
  if (errors.length) throw new Error(`${file}: ${errors[0].message}`)
  const at = (n) => `${file}:${text.slice(0, n.start).split('\n').length}`
  const lit = (n) => (n?.type === 'Literal' && typeof n.value === 'string' ? n.value : n?.type === 'TemplateLiteral' && !n.expressions.length ? n.quasis[0].value.cooked : null)
  const add = (n, key, one) => {
    if (key === null || one === null) bad.push(`${at(n)}  the text itself has to be written here, not a variable`)
    else if (!keys.has(key)) keys.set(key, { where: at(n), one })
    else if (one !== undefined) keys.get(key).one ??= one
  }
  const visit = (n, tag) => {
    if (!n || typeof n !== 'object') return
    if (Array.isArray(n)) return n.forEach((x) => visit(x, tag))
    if (n.type === 'CallExpression' && n.callee.type === 'Identifier') {
      const [a, b, c] = n.arguments
      if (n.callee.name === 'tr' || n.callee.name === 'rich') (a?.type === 'ConditionalExpression' ? [a.consequent, a.alternate] : [a]).forEach((x) => add(n, lit(x)))
      else if (n.callee.name === 'trn' || n.callee.name === 'richn') add(n, lit(c), lit(b))
      else if (n.callee.name === 'trc') add(n, lit(a) === null || lit(b) === null ? null : `${lit(a)}|${lit(b)}`)
    } else if (n.type === 'JSXElement') tag = n.openingElement.name.name
    else if (n.type === 'JSXText' && tag !== 'code' && /[A-Za-z]{2}/.test(n.value) && !FINE.test(n.value.trim())) bad.push(`${at(n)}  “${n.value.trim()}” isn’t marked with tr()`)
    else if (n.type === 'JSXAttribute' && SHOWN.has(n.name.name) && lit(n.value) !== null && /[A-Za-z]{2}/.test(lit(n.value)) && !FINE.test(lit(n.value))) bad.push(`${at(n)}  ${n.name.name}="${lit(n.value)}" isn’t marked with tr()`)
    for (const k in n) if (k !== 'type' && typeof n[k] === 'object') visit(n[k], tag)
  }
  visit(program)
}
for (const key of JSON.parse(readFileSync(new URL('server.json', LANGS), 'utf8'))) keys.set(`server|${key}`, { where: 'server' })

const names = (s) => [...new Set(s.match(/\{\w+\}|<\/?\w+>/g) ?? [])].sort().join(' ')
const mode = process.argv[2]
for (const file of readdirSync(LANGS).filter((f) => /^[a-z]{2}\.json$/.test(f))) {
  const words = JSON.parse(readFileSync(new URL(file, LANGS), 'utf8'))
  const missing = [...keys].filter(([k]) => !Object.hasOwn(words, k))
  const unused = Object.keys(words).filter((k) => !keys.has(k))
  if (mode === 'missing') console.log(JSON.stringify(Object.fromEntries(missing.map(([k, v]) => [k, v.one === undefined ? v.where : { one: v.one, where: v.where }])), null, 1))
  if (mode === 'tidy') {
    unused.forEach((k) => delete words[k])
    const sorted = Object.fromEntries(Object.keys(words).sort((a, b) => a.localeCompare(b, 'en') || (a < b ? -1 : 1)).map((k) => [k, words[k]]))
    writeFileSync(new URL(file, LANGS), JSON.stringify(sorted, null, 1) + '\n')
  }
  for (const [k, w] of Object.entries(words)) {
    const about = keys.get(k)
    if (!about) continue
    if ((about.one !== undefined) !== (typeof w === 'object')) bad.push(`${file}: “${k}” ${about.one !== undefined ? 'needs its forms (one, other)' : 'has forms, but isn’t counted'}`)
    for (const [form, t] of typeof w === 'object' ? Object.entries(w) : [['', w]])
      // One of something may leave its number out, or name it as the English does.
      if (names(t) !== names(k) && !(form === 'one' && [names(k), names(about.one)].includes(names(t.includes('{n}') ? t : t + '{n}'))) && !(form === 'one' && names(t) === names(about.one))) bad.push(`${file}: “${k}” and “${t}” don’t have the same {names} or <tags>`)
  }
  // Shown in English until someone writes it: worth saying, not worth stopping for.
  if (mode !== 'missing' && missing.length) console.warn(`${file}: ${missing.length} not translated yet, such as “${missing[0][0]}” (${missing[0][1].where}). See: node scripts/words.mjs missing`)
  if (mode !== 'missing' && mode !== 'tidy' && unused.length) bad.push(`${file}: ${unused.length} no longer used, such as “${unused[0]}”. Take them out: node scripts/words.mjs tidy`)
}
if (mode !== 'missing') {
  if (bad.length) {
    console.error(bad.join('\n'))
    process.exit(1)
  }
  console.log(`words: ${keys.size} texts, ${readdirSync(LANGS).filter((f) => /^[a-z]{2}\.json$/.test(f)).length} translated`)
}
