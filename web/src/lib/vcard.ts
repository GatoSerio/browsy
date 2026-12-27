import { tr } from './i18n'
// Contacts (vCard 2.1, 3.0 and 4.0), as phones and address books export them.

export type Labeled = { value: string; type?: string }
export type Contact = {
  name: string
  org?: string
  title?: string
  nickname?: string
  phones: Labeled[]
  emails: Labeled[]
  addresses: Labeled[]
  urls: string[]
  birthday?: string
  note?: string
  photo?: string // a data: URL
}

type Prop = { name: string; params: Record<string, string[]>; value: string }

// Long lines are folded with a space or tab; old (2.1) quoted-printable
// values with a "=" at the end of the line.
function lines(text: string): string[] {
  const raw = text.replace(/\r\n?/g, '\n').split('\n')
  const out: string[] = []
  for (let i = 0; i < raw.length; i++) {
    let l = raw[i]
    if (/^[ \t]/.test(l) && out.length) {
      out[out.length - 1] += l.slice(1)
      continue
    }
    while (/quoted-printable/i.test(l.split(':')[0]) && l.endsWith('=') && i + 1 < raw.length) l = l.slice(0, -1) + raw[++i]
    out.push(l)
  }
  return out
}

function parseLine(line: string): Prop | null {
  // The value starts at the first colon outside quotes.
  let q = false
  let at = -1
  for (let i = 0; i < line.length; i++) {
    if (line[i] === '"') q = !q
    else if (line[i] === ':' && !q) {
      at = i
      break
    }
  }
  if (at < 0) return null
  const [head, ...ps] = line.slice(0, at).split(';')
  const name = head.replace(/^.*\./, '').toUpperCase() // "item1.TEL"
  const params: Record<string, string[]> = {}
  for (const p of ps) {
    const [k, v] = p.includes('=') ? [p.slice(0, p.indexOf('=')), p.slice(p.indexOf('=') + 1)] : ['TYPE', p] // 2.1: "TEL;CELL"
    const key = k.toUpperCase()
    params[key] = [...(params[key] ?? []), ...v.replace(/"/g, '').split(',').map((s) => s.trim())]
  }
  let value = line.slice(at + 1)
  if ((params.ENCODING ?? []).some((e) => /quoted-printable/i.test(e))) value = quotedPrintable(value, params.CHARSET?.[0])
  return { name, params, value }
}

function quotedPrintable(s: string, charset = 'utf-8'): string {
  const bytes: number[] = []
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '=' && /^[0-9A-F]{2}$/i.test(s.slice(i + 1, i + 3))) {
      bytes.push(parseInt(s.slice(i + 1, i + 3), 16))
      i += 2
    } else bytes.push(s.charCodeAt(i) & 0xff)
  }
  try {
    return new TextDecoder(charset).decode(new Uint8Array(bytes))
  } catch {
    return new TextDecoder().decode(new Uint8Array(bytes))
  }
}

const unescape = (s: string) => s.replace(/\\([nN,;\\])/g, (_, c) => (c === 'n' || c === 'N' ? '\n' : c))
// Structured values (N, ADR) are split at semicolons that aren't escaped.
const parts = (s: string) => s.split(/(?<!\\);/).map((p) => unescape(p).trim())

const TYPES: Record<string, string> = { cell: tr('mobile'), mobile: tr('mobile'), home: tr('home'), work: tr('work'), fax: 'fax', pager: 'pager', main: tr('main'), other: tr('other'), iphone: 'iPhone' }
function typeOf(p: Prop): string | undefined {
  const t = (p.params.TYPE ?? []).map((x) => TYPES[x.toLowerCase()]).filter(Boolean)
  return [...new Set(t)].join(', ') || undefined
}

export function parseVCards(text: string): Contact[] {
  const out: Contact[] = []
  let cur: Prop[] | null = null
  for (const l of lines(text)) {
    if (/^begin:vcard$/i.test(l.trim())) cur = []
    else if (/^end:vcard$/i.test(l.trim())) {
      if (cur) out.push(toContact(cur))
      cur = null
    } else if (cur) {
      const p = parseLine(l)
      if (p) cur.push(p)
    }
  }
  return out
}

function toContact(props: Prop[]): Contact {
  const get = (n: string) => props.find((p) => p.name === n)
  const all = (n: string) => props.filter((p) => p.name === n)
  const c: Contact = { name: '', phones: [], emails: [], addresses: [], urls: [] }
  const n = get('N')
  const fn = get('FN') ? unescape(get('FN')!.value).trim() : ''
  if (fn) c.name = fn
  else if (n) {
    const [family, given, extra, prefix, suffix] = parts(n.value)
    c.name = [prefix, given, extra, family, suffix].filter(Boolean).join(' ')
  }
  const org = get('ORG')
  if (org) c.org = parts(org.value).filter(Boolean).join(', ') || undefined
  if (get('TITLE')) c.title = unescape(get('TITLE')!.value)
  if (get('NICKNAME')) c.nickname = unescape(get('NICKNAME')!.value)
  for (const p of all('TEL')) c.phones.push({ value: unescape(p.value).replace(/^tel:/i, ''), type: typeOf(p) })
  for (const p of all('EMAIL')) c.emails.push({ value: unescape(p.value).replace(/^mailto:/i, ''), type: typeOf(p) })
  for (const p of all('ADR')) {
    const [box, ext, street, city, region, code, country] = parts(p.value)
    const value = [box, ext, street, [code, city].filter(Boolean).join(' '), region, country].filter(Boolean).join('\n')
    if (value) c.addresses.push({ value, type: typeOf(p) })
  }
  for (const p of all('URL')) c.urls.push(unescape(p.value))
  const bday = get('BDAY')?.value
  if (bday) c.birthday = bday.replace(/^(\d{4})(\d{2})(\d{2})$/, '$1-$2-$3').replace(/T.*$/, '')
  if (get('NOTE')) c.note = unescape(get('NOTE')!.value)
  const photo = get('PHOTO')
  if (photo) {
    const v = photo.value.trim()
    if (/^data:image\//i.test(v)) c.photo = v
    else if ((photo.params.ENCODING ?? []).some((e) => /^(b|base64)$/i.test(e)) && /^[A-Za-z0-9+/=\s]+$/.test(v)) {
      const t = (photo.params.TYPE ?? []).find((x) => /^(jpe?g|png|gif|webp)$/i.test(x)) ?? 'jpeg'
      c.photo = `data:image/${t.toLowerCase().replace('jpg', 'jpeg')};base64,${v.replace(/\s/g, '')}`
    }
  }
  if (!c.name) c.name = c.org ?? c.emails[0]?.value ?? c.phones[0]?.value ?? tr('No name')
  return c
}
