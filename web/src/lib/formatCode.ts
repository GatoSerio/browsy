// The editor's Format button: Prettier, loaded the first time it is used
// (a large download no one else pays for), with only the plugins the file
// needs. The file's own style is kept where it shows one: tabs or spaces and
// their width, semicolons, and single or double quotes.
import { formatParser } from './codeLangs'
import { tr } from './i18n'

type Plugin = Promise<{ default?: unknown } & Record<string, unknown>>

const pluginsFor: Record<string, () => Plugin[]> = {
  babel: () => [import('prettier/plugins/babel'), import('prettier/plugins/estree')],
  json: () => [import('prettier/plugins/babel'), import('prettier/plugins/estree')],
  json5: () => [import('prettier/plugins/babel'), import('prettier/plugins/estree')],
  typescript: () => [import('prettier/plugins/typescript'), import('prettier/plugins/estree')],
  css: () => [import('prettier/plugins/postcss')],
  scss: () => [import('prettier/plugins/postcss')],
  less: () => [import('prettier/plugins/postcss')],
  // Pages and Markdown hold scripts, styles and code blocks of their own.
  html: () => [import('prettier/plugins/html'), import('prettier/plugins/babel'), import('prettier/plugins/estree'), import('prettier/plugins/postcss')],
  vue: () => [import('prettier/plugins/html'), import('prettier/plugins/babel'), import('prettier/plugins/estree'), import('prettier/plugins/postcss'), import('prettier/plugins/typescript')],
  yaml: () => [import('prettier/plugins/yaml')],
  markdown: () => [import('prettier/plugins/markdown'), import('prettier/plugins/babel'), import('prettier/plugins/estree'), import('prettier/plugins/postcss'), import('prettier/plugins/yaml')],
  mdx: () => [import('prettier/plugins/markdown'), import('prettier/plugins/babel'), import('prettier/plugins/estree')],
  graphql: () => [import('prettier/plugins/graphql')],
}

export const canFormat = (name: string) => formatParser(name) !== null

// The style the file already has.
function styleOf(text: string, parser: string) {
  const lines = text.split('\n')
  const indented = lines.filter((l) => /^[\t ]+\S/.test(l))
  const tabs = indented.filter((l) => l.startsWith('\t')).length
  const useTabs = tabs > indented.length / 2
  // The smallest indent most lines are a multiple of.
  let tabWidth = 2
  const spaces = indented.filter((l) => l.startsWith(' ')).map((l) => l.match(/^ +/)![0].length)
  if (spaces.length && spaces.filter((n) => n % 4 === 0).length > spaces.length * 0.9 && spaces.some((n) => n === 4)) tabWidth = 4
  const style: Record<string, unknown> = { useTabs, tabWidth, printWidth: 100 }
  if (parser === 'babel' || parser === 'typescript' || parser === 'vue') {
    const ends = lines.filter((l) => /[\w)\]'"`]\s*;?\s*$/.test(l) && !/^\s*(\/\/|\*|import\b.*\bfrom\b.*[^;]$)/.test(l))
    const withSemi = ends.filter((l) => /;\s*$/.test(l)).length
    style.semi = withSemi >= ends.length * 0.3
    const single = (text.match(/'[^'\n]*'/g) ?? []).length
    const double = (text.match(/"[^"\n]*"/g) ?? []).length
    style.singleQuote = single > double
  }
  return style
}

export class FormatError extends Error {}

// The file, tidied. Throws FormatError with a readable message when the file
// can't be read as its kind (a syntax error, with its line).
export async function formatCode(name: string, text: string): Promise<string> {
  const parser = formatParser(name)
  if (!parser) throw new FormatError(tr('Browsy can’t format this kind of file.'))
  if (parser === 'json' && !/^\s*\/[/*]/m.test(text)) return prettyJson(text, styleOf(text, parser))
  const [prettier, ...plugins] = await Promise.all([import('prettier/standalone'), ...pluginsFor[parser]()])
  try {
    return await prettier.format(text, {
      parser,
      plugins: plugins.map((p) => (p.default ?? p) as never),
      ...styleOf(text, parser),
    })
  } catch (e) {
    const err = e as { message?: string; loc?: { start?: { line?: number; column?: number } } }
    const first = (err.message ?? String(e)).split('\n')[0].replace(/\s*\(\d+:\d+\)\s*$/, '')
    const line = err.loc?.start?.line
    throw new FormatError(line ? tr('Can’t format: line {line}: {first}', { line, first }) : tr('Can’t format: {first}', { first }))
  }
}

// The smallest change that turns a into b: what they share at the start and
// the end is left alone, so the cursor and others' edits around it stay put.
export function minimalChange(a: string, b: string): { from: number; to: number; insert: string } | null {
  if (a === b) return null
  let start = 0
  const max = Math.min(a.length, b.length)
  while (start < max && a.charCodeAt(start) === b.charCodeAt(start)) start++
  let endA = a.length
  let endB = b.length
  while (endA > start && endB > start && a.charCodeAt(endA - 1) === b.charCodeAt(endB - 1)) {
    endA--
    endB--
  }
  return { from: start, to: endA, insert: b.slice(start, endB) }
}

// JSON laid out one value per line, without Prettier: nothing to download,
// and numbers stay exactly as written (JSON.parse would round 2^53 and up).
function prettyJson(text: string, style: Record<string, unknown>): string {
  try {
    JSON.parse(text)
  } catch (e) {
    const m = String((e as Error).message)
    const pos = m.match(/position (\d+)/)
    const line = pos ? text.slice(0, +pos[1]).split('\n').length : 0
    throw new FormatError(tr('Can’t format: {x}{x2}', { x: line ? tr('line {line}: ', { line }) : '', x2: m.replace(/\s*\(line \d+ column \d+\)|\s*at position \d+.*$/, '') }))
  }
  const unit = style.useTabs ? '\t' : ' '.repeat(style.tabWidth as number)
  let out = ''
  let depth = 0
  for (let i = 0; i < text.length; i++) {
    const c = text[i]
    if (c === '"') {
      let j = i + 1
      while (j < text.length && text[j] !== '"') j += text[j] === '\\' ? 2 : 1
      out += text.slice(i, j + 1)
      i = j
    } else if (c === '{' || c === '[') {
      // An empty object or array stays as {} or [].
      let j = i + 1
      while (/\s/.test(text[j] ?? '')) j++
      if (text[j] === (c === '{' ? '}' : ']')) {
        out += c + text[j]
        i = j
      } else out += c + '\n' + unit.repeat(++depth)
    } else if (c === '}' || c === ']') out += '\n' + unit.repeat(--depth) + c
    else if (c === ',') out += ',\n' + unit.repeat(depth)
    else if (c === ':') out += ': '
    else if (!/\s/.test(c)) out += c
  }
  return out + '\n'
}
