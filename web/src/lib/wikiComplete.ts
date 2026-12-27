import { tr } from './i18n'
import { Prec, StateEffect, StateField, type EditorState, type Extension } from '@codemirror/state'
import { EditorView, keymap, showTooltip, type Tooltip } from '@codemirror/view'
import { fuzzy } from './wikilinks'

// Typing [[ in a Markdown note offers the names of the other notes: arrows
// pick one, Enter or Tab puts it in (with the closing ]]), Escape hides
// the list.

type Open = { from: number; query: string; sel: number; items: string[] }

const move = StateEffect.define<number>()
const dismiss = StateEffect.define<number>() // at this [[ position

const MAX = 8

function match(state: EditorState): { from: number; query: string } | null {
  const sel = state.selection.main
  if (!sel.empty) return null
  const line = state.doc.lineAt(sel.head)
  const before = line.text.slice(Math.max(0, sel.head - line.from - 200), sel.head - line.from)
  const m = /\[\[([^\]|#\n]*)$/.exec(before)
  if (!m) return null
  return { from: sel.head - m[1].length, query: m[1] }
}

export function wikiComplete(names: () => string[]): Extension {
  const field = StateField.define<{ open: Open | null; dismissed: number }>({
    create: () => ({ open: null, dismissed: -1 }),
    update(v, tr) {
      let dismissed = v.dismissed
      for (const e of tr.effects) if (e.is(dismiss)) dismissed = e.value
      const m = match(tr.state)
      if (!m || m.from === dismissed) return { open: null, dismissed: m ? dismissed : -1 }
      let sel = v.open && v.open.from === m.from ? v.open.sel : 0
      let items = v.open && v.open.from === m.from && v.open.query === m.query ? v.open.items : null
      if (!items) {
        const all = names()
        items = m.query
          ? all
              .map((n) => ({ n, s: fuzzy(m.query, n) }))
              .filter((x) => x.s >= 0)
              .sort((a, b) => b.s - a.s)
              .map((x) => x.n)
          : all
        items = items.slice(0, MAX)
        sel = 0
      }
      for (const e of tr.effects) if (e.is(move)) sel = (sel + e.value + items.length) % Math.max(items.length, 1)
      return { open: items.length ? { ...m, sel, items } : null, dismissed }
    },
    provide: (f) =>
      showTooltip.compute([f], (state): Tooltip | null => {
        const o = state.field(f).open
        if (!o) return null
        return {
          pos: o.from,
          above: false,
          create: (view) => {
            const dom = document.createElement('div')
            dom.className = 'cm-wiki-complete'
            dom.setAttribute('role', 'listbox')
            dom.setAttribute('aria-label', tr('Notes'))
            o.items.forEach((n, i) => {
              const el = document.createElement('div')
              el.textContent = n
              el.setAttribute('role', 'option')
              el.setAttribute('aria-selected', String(i === o.sel))
              el.onmousedown = (e) => {
                e.preventDefault()
                accept(view, field, i)
              }
              dom.appendChild(el)
            })
            return { dom }
          },
        }
      }),
  })
  return [
    field,
    Prec.highest(
      keymap.of([
        { key: 'ArrowDown', run: (v) => step(v, field, 1) },
        { key: 'ArrowUp', run: (v) => step(v, field, -1) },
        { key: 'Enter', run: (v) => accept(v, field) },
        { key: 'Tab', run: (v) => accept(v, field) },
        {
          key: 'Escape',
          run: (v) => {
            const o = v.state.field(field).open
            if (!o) return false
            v.dispatch({ effects: dismiss.of(o.from) })
            return true
          },
        },
      ]),
    ),
    EditorView.baseTheme({
      '.cm-tooltip:has(> .cm-wiki-complete)': { border: '1px solid var(--color-edge)', backgroundColor: 'var(--color-raised)', borderRadius: '8px', overflow: 'hidden' },
      '.cm-wiki-complete': { minWidth: '12rem', maxWidth: '24rem', padding: '4px', fontSize: '13px' },
      '.cm-wiki-complete > div': { padding: '4px 8px', borderRadius: '6px', cursor: 'pointer', color: '#e2e8f0', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' },
      '.cm-wiki-complete > div[aria-selected=true]': { backgroundColor: 'rgba(2,132,199,0.35)' },
    }),
  ]
}

type Field = StateField<{ open: Open | null; dismissed: number }>

function step(view: EditorView, field: Field, d: number): boolean {
  if (!view.state.field(field).open) return false
  view.dispatch({ effects: move.of(d) })
  return true
}

function accept(view: EditorView, field: Field, i?: number): boolean {
  const o = view.state.field(field).open
  if (!o) return false
  const name = o.items[i ?? o.sel]
  const head = view.state.selection.main.head
  const closed = view.state.doc.sliceString(head, head + 2) === ']]'
  const insert = name + (closed ? '' : ']]')
  view.dispatch({
    changes: { from: o.from, to: head, insert },
    selection: { anchor: o.from + name.length + 2 },
  })
  return true
}
