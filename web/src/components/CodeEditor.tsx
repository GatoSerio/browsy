// CodeMirror editor for the text editor: syntax highlighting, line numbers
// for code, search and replace (Ctrl/Cmd+F), undo history, and indenting with
// Tab. Loaded only when a file is opened for editing; each language is a
// separate small download, fetched when a file of that kind is opened.
import { useEffect, useRef, useState } from 'react'
import { EditorState, Compartment, type Extension } from '@codemirror/state'
import {
  EditorView,
  crosshairCursor,
  drawSelection,
  dropCursor,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
  rectangularSelection,
} from '@codemirror/view'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { bracketMatching, foldGutter, foldKeymap, HighlightStyle, indentOnInput, Language, LanguageSupport, StreamLanguage, syntaxHighlighting } from '@codemirror/language'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { highlightTree, tags as t } from '@lezer/highlight'
import { StyleModule } from 'style-mod'
import { isProse, langOf } from '../lib/codeLangs'

async function language(name: string): Promise<Extension | null> {
  const legacy = async (m: Promise<Record<string, unknown>>, key: string) => StreamLanguage.define((await m)[key] as Parameters<typeof StreamLanguage.define>[0])
  const clike = (key: string) => legacy(import('@codemirror/legacy-modes/mode/clike'), key)
  switch (langOf(name)) {
    case 'markdown':
      return (await import('@codemirror/lang-markdown')).markdown()
    case 'javascript':
      return (await import('@codemirror/lang-javascript')).javascript({ jsx: true })
    case 'typescript':
      return (await import('@codemirror/lang-javascript')).javascript({ jsx: true, typescript: true })
    case 'json':
      return (await import('@codemirror/lang-json')).json()
    case 'python':
      return (await import('@codemirror/lang-python')).python()
    case 'html':
      return (await import('@codemirror/lang-html')).html()
    case 'css':
      return (await import('@codemirror/lang-css')).css()
    case 'less':
      return legacy(import('@codemirror/legacy-modes/mode/css'), 'less')
    case 'sass':
      return legacy(import('@codemirror/legacy-modes/mode/sass'), 'sass')
    case 'yaml':
      return (await import('@codemirror/lang-yaml')).yaml()
    case 'go':
      return (await import('@codemirror/lang-go')).go()
    case 'sql':
      return (await import('@codemirror/lang-sql')).sql()
    case 'xml':
      return (await import('@codemirror/lang-xml')).xml()
    case 'shell':
      return legacy(import('@codemirror/legacy-modes/mode/shell'), 'shell')
    case 'toml':
      return legacy(import('@codemirror/legacy-modes/mode/toml'), 'toml')
    case 'properties':
      return legacy(import('@codemirror/legacy-modes/mode/properties'), 'properties')
    case 'dockerfile':
      return legacy(import('@codemirror/legacy-modes/mode/dockerfile'), 'dockerFile')
    case 'rust':
      return legacy(import('@codemirror/legacy-modes/mode/rust'), 'rust')
    case 'ruby':
      return legacy(import('@codemirror/legacy-modes/mode/ruby'), 'ruby')
    case 'c':
    case 'cpp':
    case 'csharp':
    case 'java':
    case 'kotlin':
    case 'scala':
    case 'dart':
      return clike(langOf(name)!)
    case 'groovy':
      return legacy(import('@codemirror/legacy-modes/mode/groovy'), 'groovy')
    case 'lua':
      return legacy(import('@codemirror/legacy-modes/mode/lua'), 'lua')
    case 'swift':
      return legacy(import('@codemirror/legacy-modes/mode/swift'), 'swift')
    case 'r':
      return legacy(import('@codemirror/legacy-modes/mode/r'), 'r')
    case 'perl':
      return legacy(import('@codemirror/legacy-modes/mode/perl'), 'perl')
    case 'powershell':
      return legacy(import('@codemirror/legacy-modes/mode/powershell'), 'powerShell')
    case 'haskell':
      return legacy(import('@codemirror/legacy-modes/mode/haskell'), 'haskell')
    case 'clojure':
      return legacy(import('@codemirror/legacy-modes/mode/clojure'), 'clojure')
    case 'lisp':
      return legacy(import('@codemirror/legacy-modes/mode/commonlisp'), 'commonLisp')
    case 'scheme':
      return legacy(import('@codemirror/legacy-modes/mode/scheme'), 'scheme')
    case 'julia':
      return legacy(import('@codemirror/legacy-modes/mode/julia'), 'julia')
    case 'fortran':
      return legacy(import('@codemirror/legacy-modes/mode/fortran'), 'fortran')
    case 'cmake':
      return legacy(import('@codemirror/legacy-modes/mode/cmake'), 'cmake')
    case 'vb':
      return legacy(import('@codemirror/legacy-modes/mode/vb'), 'vb')
    case 'pascal':
      return legacy(import('@codemirror/legacy-modes/mode/pascal'), 'pascal')
    case 'erlang':
      return legacy(import('@codemirror/legacy-modes/mode/erlang'), 'erlang')
    case 'elm':
      return legacy(import('@codemirror/legacy-modes/mode/elm'), 'elm')
    case 'crystal':
      return legacy(import('@codemirror/legacy-modes/mode/crystal'), 'crystal')
    case 'd':
      return legacy(import('@codemirror/legacy-modes/mode/d'), 'd')
    case 'tcl':
      return legacy(import('@codemirror/legacy-modes/mode/tcl'), 'tcl')
    case 'fsharp':
      return legacy(import('@codemirror/legacy-modes/mode/mllike'), 'fSharp')
    case 'ocaml':
      return legacy(import('@codemirror/legacy-modes/mode/mllike'), 'oCaml')
    case 'verilog':
      return legacy(import('@codemirror/legacy-modes/mode/verilog'), 'verilog')
    case 'vhdl':
      return legacy(import('@codemirror/legacy-modes/mode/vhdl'), 'vhdl')
    case 'latex':
      return legacy(import('@codemirror/legacy-modes/mode/stex'), 'stex')
    case 'diff':
      return legacy(import('@codemirror/legacy-modes/mode/diff'), 'diff')
    case 'protobuf':
      return legacy(import('@codemirror/legacy-modes/mode/protobuf'), 'protobuf')
    case 'gherkin':
      return legacy(import('@codemirror/legacy-modes/mode/gherkin'), 'gherkin')
    case 'email':
      return legacy(import('@codemirror/legacy-modes/mode/mbox'), 'mbox')
    case 'log':
      return logs
    case 'cooklang':
      return cooklang
    default:
      return null
  }
}

// Log files: errors in red, warnings in amber, info in blue, debug dimmed,
// and the time at the start of a line set apart.
// A level is a capitalised word (ERROR), or any case in brackets ([error]) or after level=.
const level = (words: string) => ({
  bare: new RegExp(`^(?:${words.toUpperCase()})\\b:?`),
  any: new RegExp(`^(?:${words})$`, 'i'),
  bracketed: new RegExp(`^\\[(?:${words})\\]:?`, 'i'),
})
const LEVELS: [ReturnType<typeof level>, string][] = [
  [level('fatal|panic|crit|critical|err|error|fail|failed|failure|severe|alert|emerg'), 'invalid'],
  [level('warn|warning'), 'typeName'],
  [level('info|notice'), 'propertyName'],
  [level('debug|trace|verbose'), 'comment'],
]
const logs = StreamLanguage.define<{ level: string | null }>({
  name: 'log',
  startState: () => ({ level: null }),
  token(stream, state) {
    if (stream.sol()) {
      state.level = null
      if (stream.match(/^\[?\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2}([.,]\d+)?)?(Z|[+-]\d{2}:?\d{2})?\]?/) || stream.match(/^\[?\w{3} [ \d]\d \d{2}:\d{2}:\d{2}\]?/) || stream.match(/^\[?\d{2}:\d{2}:\d{2}([.,]\d+)?\]?/))
        return 'meta'
    }
    if (stream.eatSpace()) return null
    for (const [re, style] of LEVELS)
      if (stream.match(re.bare) || stream.match(re.bracketed)) {
        state.level = style
        return style
      }
    const kv = stream.match(/^level=(\w+)/) as RegExpMatchArray | null
    if (kv) {
      const style = LEVELS.find(([re]) => re.any.test(kv[1]))?.[1] ?? 'comment'
      state.level = style
      return style
    }
    if (stream.match(/^"(?:[^"\\]|\\.)*"/)) return 'string'
    // A number on its own, not the digits inside a word or a date.
    if (stream.match(/^\d+(\.\d+)?(?=[\s,;)\]]|$)/)) return 'number'
    stream.eatWhile(/[^\s"]/)
    return state.level === 'invalid' ? 'invalid' : null
  },
})

// Cooklang: frontmatter, sections, notes, comments, and the ingredients,
// cookware and timers in the steps (the same colours as the recipe view).
const cooklang = StreamLanguage.define<{ line: number; front: 0 | 1 | 2 }>({
  name: 'cooklang',
  startState: () => ({ line: 0, front: 0 }),
  copyState: (s) => ({ ...s }),
  blankLine: (s) => {
    s.line++
  },
  token(stream, state) {
    if (stream.sol()) {
      const first = state.line++ === 0
      if (first && stream.match(/^---\s*$/)) {
        state.front = 1
        return 'meta'
      }
      if (state.front === 1) {
        if (stream.match(/^---\s*$/)) {
          state.front = 2
          return 'meta'
        }
        if (stream.match(/^\s*-?\s*[^:]+:/)) return 'propertyName'
        stream.skipToEnd()
        return 'string'
      }
      if (stream.match(/^\s*--.*$/)) return 'comment'
      if (stream.match(/^\s*>>.*$/)) return 'propertyName'
      if (stream.match(/^\s*>.*$/)) return 'quote'
      if (stream.match(/^\s*=+.*$/)) return 'heading'
    }
    if (state.front === 1) {
      stream.skipToEnd()
      return 'string'
    }
    if (stream.match(/^--\s.*$/) || stream.match(/^\[-.*?-\]/)) return 'comment'
    if (stream.match(/^@\??[^@#~{}\n]{1,60}?\{[^}]{0,300}\}(\([^)]{0,300}\))?/u) || stream.match(/^@\??[\p{L}\p{N}_-]+(\([^)]{0,300}\))?/u)) return 'typeName'
    if (stream.match(/^#[^@#~{}\n]{1,40}?\{[^}]{0,300}\}/u) || stream.match(/^#[\p{L}\p{N}_-]+/u)) return 'propertyName'
    if (stream.match(/^~[^@#~{}\n]{0,30}?\{[^}]{0,300}\}/u)) return 'keyword'
    if (!stream.eatWhile(/[^@#~\-[]/)) stream.next()
    return null
  },
})

// Colours from the app's slate/sky palette.
const theme = EditorView.theme(
  {
    '&': { height: '100%', backgroundColor: 'var(--color-slate-950)', color: 'var(--color-slate-100)' },
    '.cm-scroller': { fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace', lineHeight: '1.6' },
    '.cm-content': { padding: '16px 0 calc(16px + env(safe-area-inset-bottom))', caretColor: 'var(--color-sky-400)' },
    '.cm-line': { padding: '0 16px' },
    '.cm-gutters': { backgroundColor: 'var(--color-slate-950)', color: 'var(--color-slate-600)', border: 'none' },
    '.cm-activeLineGutter': { backgroundColor: 'var(--color-slate-900)', color: 'var(--color-slate-400)' },
    '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--color-slate-900) 50%, transparent)' },
    '&.cm-focused .cm-cursor': { borderLeftColor: 'var(--color-sky-400)' },
    '&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection': { backgroundColor: 'var(--color-sky-900) !important' },
    '.cm-selectionMatch': { backgroundColor: 'color-mix(in srgb, var(--color-blue-900) 40%, transparent)' },
    '.cm-matchingBracket': { backgroundColor: 'var(--color-slate-700)', outline: 'none' },
    '.cm-searchMatch': { backgroundColor: 'color-mix(in srgb, var(--color-yellow-700) 67%, transparent)' },
    '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'var(--color-yellow-600)' },
    '.cm-panels': { backgroundColor: 'var(--color-slate-900)', color: 'var(--color-slate-200)', borderColor: 'var(--color-slate-800)' },
    '.cm-panels-top': { borderBottom: '1px solid var(--color-slate-800)' },
    '.cm-panel.cm-search': { padding: '8px 12px', fontSize: '14px' },
    '.cm-panel.cm-search input, .cm-panel.cm-search button': { fontSize: '14px' },
    '.cm-textfield': { backgroundColor: 'var(--color-slate-950)', border: '1px solid var(--color-slate-700)', borderRadius: '6px', color: 'var(--color-slate-100)', padding: '4px 8px' },
    '.cm-button': { backgroundImage: 'none', backgroundColor: 'var(--color-slate-800)', border: '1px solid var(--color-slate-700)', borderRadius: '6px', color: 'var(--color-slate-200)', padding: '4px 10px' },
    '.cm-panel.cm-search label': { color: 'var(--color-slate-400)' },
    '.cm-foldPlaceholder': { backgroundColor: 'var(--color-slate-800)', border: 'none', color: 'var(--color-slate-400)' },
    // 16px on phones so iOS doesn't zoom into the editor.
    '@media (max-width: 639px)': { '.cm-scroller': { fontSize: '16px' } },
    '@media (min-width: 640px)': { '.cm-scroller': { fontSize: '14px' } },
  },
  { dark: true },
)

const highlight = HighlightStyle.define([
  { tag: [t.keyword, t.operatorKeyword, t.modifier], color: 'var(--color-purple-400)' },
  { tag: [t.string, t.special(t.string), t.regexp], color: 'var(--color-green-300)' },
  { tag: [t.number, t.bool, t.null, t.atom], color: 'var(--color-orange-300)' },
  { tag: [t.comment, t.meta], color: 'var(--color-slate-500)', fontStyle: 'italic' },
  { tag: [t.function(t.variableName), t.function(t.propertyName)], color: 'var(--color-sky-300)' },
  { tag: [t.typeName, t.className, t.namespace], color: 'var(--color-amber-300)' },
  { tag: [t.propertyName, t.attributeName], color: 'var(--color-blue-300)' },
  { tag: [t.tagName], color: 'var(--color-pink-400)' },
  { tag: [t.definition(t.variableName)], color: 'var(--color-slate-200)' },
  { tag: t.heading, color: 'var(--color-sky-300)', fontWeight: '700' },
  { tag: t.strong, fontWeight: '700' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.strikethrough, textDecoration: 'line-through' },
  { tag: [t.link, t.url], color: 'var(--color-sky-400)', textDecoration: 'underline' },
  { tag: [t.monospace], color: 'var(--color-rose-300)' },
  { tag: [t.quote], color: 'var(--color-slate-400)' },
  { tag: t.processingInstruction, color: 'var(--color-slate-500)' }, // Markdown marks (#, -, **)
  { tag: t.invalid, color: 'var(--color-red-400)' },
  { tag: t.inserted, color: 'var(--color-green-300)' }, // diffs: added lines
  { tag: t.deleted, color: 'var(--color-red-300)' }, // removed lines
  { tag: t.changed, color: 'var(--color-orange-300)' },
])

// StaticCode shows a piece of code in colour without an editor: cheaper
// when there are many on a page, as in a notebook.
export function StaticCode({ code, name, className }: { code: string; name: string; className?: string }) {
  const [nodes, setNodes] = useState<React.ReactNode[] | null>(null)
  useEffect(() => {
    let live = true
    if (highlight.module) StyleModule.mount(document, highlight.module)
    language(name).then((ext) => {
      const lang = ext instanceof LanguageSupport ? ext.language : ext instanceof Language ? ext : null
      if (!live || !lang || code.length > 200_000) return
      const out: React.ReactNode[] = []
      let pos = 0
      highlightTree(lang.parser.parse(code), highlight, (from, to, classes) => {
        if (from > pos) out.push(code.slice(pos, from))
        out.push(
          <span key={from} className={classes}>
            {code.slice(from, to)}
          </span>,
        )
        pos = to
      })
      if (pos < code.length) out.push(code.slice(pos))
      setNodes(out)
    })
    return () => {
      live = false
    }
  }, [code, name])
  return <pre className={className}>{nodes ?? code}</pre>
}

export default function CodeEditor({
  value,
  name,
  readOnly,
  autoFocus,
  onChange,
  onReady,
  extensions: more,
  wrap,
}: {
  value: string
  name: string
  readOnly: boolean
  autoFocus?: boolean
  onChange: (text: string) => void
  onReady?: (view: EditorView | null) => void
  extensions?: Extension // added when the editor is made (live editing)
  wrap?: boolean // wrap long lines (default: prose wraps, code doesn't)
}) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const lang = useRef(new Compartment())
  const ro = useRef(new Compartment())
  const wrapping = useRef(new Compartment())
  const change = useRef(onChange)
  change.current = onChange

  useEffect(() => {
    const prose = isProse(name)
    const extensions: Extension[] = [
      highlightSpecialChars(),
      history(),
      drawSelection(),
      dropCursor(),
      indentOnInput(),
      bracketMatching(),
      rectangularSelection(),
      crosshairCursor(),
      highlightActiveLine(),
      highlightSelectionMatches(),
      search({ top: true }),
      syntaxHighlighting(highlight),
      keymap.of([...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap, indentWithTab]),
      theme,
      lang.current.of([]),
      ro.current.of(EditorState.readOnly.of(readOnly)),
      EditorView.contentAttributes.of({ 'aria-label': 'File contents', spellcheck: prose ? 'true' : 'false', autocapitalize: 'off' }),
      EditorView.updateListener.of((u) => {
        if (u.docChanged) change.current(u.state.doc.toString())
      }),
      wrapping.current.of((wrap ?? prose) ? EditorView.lineWrapping : []),
      prose ? [] : [lineNumbers(), highlightActiveLineGutter(), foldGutter()],
      more ?? [],
    ]
    const v = new EditorView({ state: EditorState.create({ doc: value, extensions }), parent: host.current! })
    view.current = v
    onReady?.(v)
    if (autoFocus && !readOnly) v.focus()
    let alive = true
    language(name).then((l) => {
      if (alive && l) v.dispatch({ effects: lang.current.reconfigure(l) })
    })
    return () => {
      alive = false
      onReady?.(null)
      v.destroy()
      view.current = null
    }
    // The editor is made once per file (and live session: the caller keys it);
    // value and readOnly changes are applied below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [name])

  // A reload (or "replace" after a conflict) brings new text from outside.
  useEffect(() => {
    const v = view.current
    if (v && v.state.doc.toString() !== value) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value } })
  }, [value])

  useEffect(() => {
    view.current?.dispatch({ effects: ro.current.reconfigure(EditorState.readOnly.of(readOnly)) })
  }, [readOnly])

  useEffect(() => {
    if (wrap !== undefined) view.current?.dispatch({ effects: wrapping.current.reconfigure(wrap ? EditorView.lineWrapping : []) })
  }, [wrap])

  return <div ref={host} className="h-full min-h-0" />
}
