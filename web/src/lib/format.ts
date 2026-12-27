import { digits, locale, tr } from './i18n'
export function formatBytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024
    i++
  }
  return `${digits(n, i === 0 || n >= 100 ? 0 : 1)} ${units[i]}`
}

const dateFmt = new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' })
const shortFmt = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'short', year: 'numeric' })

// A weekday for a narrow column. Some languages write “segunda” even for the
// short one, so what is long is cut to three letters.
export const shortDay = (d: Date) => {
  const day = d.toLocaleDateString(locale, { weekday: 'short' }).replace('.', '')
  return day.length > 4 ? day.slice(0, 3) : day
}

export const formatDate = (iso: string) => dateFmt.format(new Date(iso))
export const formatShortDate = (iso: string) => shortFmt.format(new Date(iso))

export type Kind = 'folder' | 'image' | 'video' | 'audio' | 'pdf' | 'text' | 'document' | 'archive' | 'other'

const ext = (name: string) => name.slice(name.lastIndexOf('.') + 1).toLowerCase()

const kinds: Record<string, Kind> = {}
const add = (k: Kind, list: string) => list.split(' ').forEach((e) => (kinds[e] = k))
add('image', 'jpg jpeg png gif webp avif bmp svg ico heic heif tif tiff cr2 cr3 nef arw dng raf orf rw2')
add('video', 'mp4 m4v webm mov mkv ogv avi wmv mpg mpeg ts m2ts 3gp')
add('audio', 'mp3 m4a m4b mka aac wav flac ogg oga opus wma')
add('pdf', 'pdf')
add('document', 'doc docx docm xls xlsx xlsm ppt pptx pptm odt ods odp rtf epub cbz cbr')
add('archive', 'zip rar 7z tar gz tgz bz2 xz zst iso dmg')
add(
  'text',
  'txt md markdown mdx log csv tsv json jsonl json5 jsonc geojson webmanifest ipynb xml plist csproj vbproj fsproj props targets xsd xsl xslt rss atom kml gpx yml yaml toml ini cfg conf properties env editorconfig gitattributes gitignore dockerignore npmrc babelrc eslintrc prettierrc lock sh bash zsh ps1 psm1 bat cmd makefile mk dockerfile containerfile cmake gradle py pyw js mjs cjs ts tsx mts cts jsx vue svelte astro go rs java kt kts scala sc groovy dart swift c h cpp hpp cc cxx hh cs rb php lua r pl pm hs clj cljs edn lisp el scm rkt jl f90 f95 vb vbs pas erl ex exs elm cr d tcl fs fsx ml mli v sv vhd vhdl html htm css scss sass less sql graphql gql proto tf hcl nix diff patch feature srt vtt ass lrc nfo rst adoc asciidoc org tex sty cls bib eml m3u m3u8 pls cue cook vcf vcard ics ical ifb',
)

// Text files known by their whole name (Makefile, Dockerfile, README…).
const textNames = new Set('readme license makefile dockerfile containerfile gemfile rakefile procfile vagrantfile jenkinsfile caddyfile justfile brewfile'.split(' '))

// What each kind is called, for people.
export const kindLabel: Record<Kind, string> = {
  folder: tr('Folder'),
  image: tr('Image'),
  video: tr('Video'),
  audio: tr('Audio'),
  pdf: tr('PDF document'),
  text: tr('Text'),
  document: tr('Document'),
  archive: tr('Archive'),
  other: tr('File'),
}

export function kindOf(name: string, isDir = false): Kind {
  if (isDir) return 'folder'
  if (!name.includes('.')) return textNames.has(name.toLowerCase()) ? 'text' : 'other'
  return kinds[ext(name)] ?? 'other'
}

// Image formats browsers show directly; others (HEIC, TIFF, RAW) are previewed
// through a large server-made JPEG.
export const browserImage = (name: string) => ['jpg', 'jpeg', 'png', 'gif', 'webp', 'avif', 'bmp', 'svg', 'ico'].includes(ext(name))

// Office formats the server turns into a readable preview.
export const officePreview = (name: string) => ['docx', 'docm', 'xlsx', 'xlsm', 'pptx', 'pptm', 'odt', 'ods', 'odp'].includes(ext(name))

// Kinds the server can make thumbnails for; comics and e-books by their cover.
export const hasThumb = (kind: Kind, name = '') => kind === 'image' || kind === 'video' || kind === 'pdf' || kind === 'audio' || /\.(cbz|epub)$/i.test(name)

// Formats a browser may not play or show natively.
export const isEpub = (name: string) => ext(name) === 'epub'
export const isComic = (name: string) => ext(name) === 'cbz'
export const isFont = (name: string) => ['ttf', 'otf', 'woff', 'woff2'].includes(ext(name))
export const isModel = (name: string) => ['stl', 'obj', 'ply', 'gltf', 'glb', '3mf'].includes(ext(name))

export const maybeUnsupported = (name: string) => ['mkv', 'heic', 'heif', 'avi', 'wmv'].includes(ext(name))

export function joinPath(...parts: string[]) {
  return parts.filter(Boolean).join('/')
}

export function parentOf(path: string) {
  const i = path.lastIndexOf('/')
  return i < 0 ? '' : path.slice(0, i)
}

// Resolves "a/../b.png" style paths against a folder; null if it leaves the disk.
export function joinRelative(dir: string, href: string): string | null {
  const clean = decodeURIComponent(href.split(/[?#]/)[0])
  const out = dir ? dir.split('/') : []
  for (const part of clean.split('/')) {
    if (part === '' || part === '.') continue
    if (part === '..') {
      if (!out.length) return null
      out.pop()
    } else out.push(part)
  }
  return out.join('/')
}

// Archives Browsy can look inside and extract (same list as the server).
export const canOpenArchive = (name: string) => /\.(zip|tar|tgz|tbz2?|txz|tzst|gz|bz2|xz|zst)$/i.test(name)

// "45 min", "3 h 20 min"
export function hours(s: number) {
  const m = Math.round(s / 60)
  return m < 60 ? tr('{x} min', { x: m }) : tr('{x} h {x2} min', { x: Math.floor(m / 60), x2: m % 60 })
}
