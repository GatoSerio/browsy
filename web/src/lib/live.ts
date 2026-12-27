import { tr } from './i18n'
// Live editing in CodeMirror: keeps the editor in step with everyone else in
// the file through Browsy's /api/live endpoints (the central authority
// @codemirror/collab expects), and shows where the others are.
import { collab, getSyncedVersion, receiveUpdates, sendableUpdates } from '@codemirror/collab'
import { ChangeSet, StateEffect, StateField, type EditorState, type Extension } from '@codemirror/state'
import { Decoration, EditorView, ViewPlugin, WidgetType, type DecorationSet, type ViewUpdate } from '@codemirror/view'
import { api, ApiError, type LivePerson, type LivePull, type LiveTarget } from '../api'
import { colorFor } from '../components/Avatar'

export const newClientID = () => Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(36).padStart(2, '0')).join('')

// What the editor around it shows: who is here and how saving goes.
export type LiveInfo = {
  people: LivePerson[]
  status: '' | 'error'
  note: string
  unsaved: boolean // on the server, not in the file yet
  pending: boolean // typed here, not on the server yet
  canWrite: boolean
  offline: boolean
}

export type LiveOptions = {
  target: LiveTarget
  session: string
  client: string
  version: number
  rev: number
  people: LivePerson[]
  onInfo: (i: Partial<LiveInfo>) => void
  // The session ended (the file changed from outside, or the server
  // restarted): open the file again. unsent is what was typed here and never
  // reached the server, if anything.
  onReset: (unsent: string | null) => void
}

// ---- the others' cursors ----

const setPeople = StateEffect.define<LivePerson[]>()

class Caret extends WidgetType {
  constructor(
    readonly name: string,
    readonly color: string,
  ) {
    super()
  }
  eq(o: Caret) {
    return o.name === this.name && o.color === this.color
  }
  toDOM() {
    const caret = document.createElement('span')
    caret.className = 'cm-live-caret'
    caret.style.borderColor = this.color
    const label = document.createElement('span')
    label.className = 'cm-live-name'
    label.style.backgroundColor = this.color
    label.textContent = this.name
    caret.append(label)
    return caret
  }
  ignoreEvent() {
    return true
  }
}

function decorate(people: LivePerson[], state: EditorState): DecorationSet {
  const len = state.doc.length
  const ranges = []
  for (const p of people) {
    if (p.anchor === undefined || p.head === undefined) continue
    const a = Math.min(p.anchor, len)
    const h = Math.min(p.head, len)
    const color = colorFor(p.name)
    if (a !== h) ranges.push(Decoration.mark({ attributes: { style: `background-color: ${color}40` } }).range(Math.min(a, h), Math.max(a, h)))
    ranges.push(Decoration.widget({ widget: new Caret(p.guest ? p.name + tr(' (guest)') : p.name, color), side: 1 }).range(h))
  }
  return Decoration.set(ranges, true)
}

const peopleField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(deco, tr) {
    deco = deco.map(tr.changes)
    for (const e of tr.effects) if (e.is(setPeople)) deco = decorate(e.value, tr.state)
    return deco
  },
  provide: (f) => EditorView.decorations.from(f),
})

const caretTheme = EditorView.baseTheme({
  '.cm-live-caret': { position: 'relative', borderLeft: '2px solid', marginLeft: '-1px', marginRight: '-1px', pointerEvents: 'none' },
  '.cm-live-name': {
    position: 'absolute',
    bottom: '100%',
    left: '-2px',
    padding: '0 4px',
    borderRadius: '3px 3px 3px 0',
    color: 'white',
    fontSize: '11px',
    lineHeight: '16px',
    fontFamily: 'ui-sans-serif, system-ui, sans-serif',
    whiteSpace: 'nowrap',
    opacity: '0.9',
  },
})

// ---- staying in step ----

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

export function liveEditing(o: LiveOptions): Extension {
  const plugin = ViewPlugin.fromClass(
    class {
      done = false
      pushing = false
      rev = o.rev
      people = o.people
      aborter = new AbortController()
      cursorTimer = 0

      constructor(readonly view: EditorView) {
        queueMicrotask(() => this.showPeople(this.people))
        this.pull()
      }

      update(u: ViewUpdate) {
        if (u.docChanged) {
          o.onInfo({ pending: true })
          this.push()
        } else if (u.selectionSet) {
          this.sendCursor()
        }
      }

      destroy() {
        this.done = true
        this.aborter.abort()
        clearTimeout(this.cursorTimer)
        api.liveLeave(o.target, o.session, o.client)
      }

      // The others' cursors are at the server's version: move them along
      // what was typed here and isn't there yet.
      showPeople(people: LivePerson[]) {
        this.people = people
        const pending = sendableUpdates(this.view.state)
        const others = people
          .filter((p) => p.client !== o.client)
          .map((p) => {
            if (p.anchor === undefined || p.head === undefined) return p
            let { anchor, head } = p
            for (const u of pending) {
              anchor = u.changes.mapPos(anchor, -1)
              head = u.changes.mapPos(head, -1)
            }
            return { ...p, anchor, head }
          })
        if (!this.done) this.view.dispatch({ effects: setPeople.of(others) })
      }

      reset() {
        if (this.done) return
        this.done = true
        this.aborter.abort()
        const unsent = sendableUpdates(this.view.state).length ? this.view.state.doc.toString() : null
        o.onReset(unsent)
      }

      async push() {
        const updates = sendableUpdates(this.view.state)
        if (this.pushing || this.done || !updates.length) return
        this.pushing = true
        const version = getSyncedVersion(this.view.state)
        const sel = this.view.state.selection.main
        let retry = 100
        try {
          const r = await api.livePush(o.target, {
            session: o.session,
            client: o.client,
            version,
            updates: updates.map((u) => ({ clientID: u.clientID, changes: u.changes.toJSON() })),
            anchor: sel.anchor,
            head: sel.head,
          })
          if (r.reset) return this.reset()
          // ok false: someone else's changes came first. The pull brings
          // them; ours are moved past them and sent again.
          o.onInfo({ offline: false })
        } catch (e) {
          if (e instanceof ApiError && e.status === 403) {
            o.onInfo({ canWrite: false, status: 'error', note: errorOf(e) })
            return
          }
          if (e instanceof ApiError && e.status === 400) {
            o.onInfo({ status: 'error', note: errorOf(e) })
            return
          }
          o.onInfo({ offline: true })
          retry = 2000
        } finally {
          this.pushing = false
        }
        if (sendableUpdates(this.view.state).length) setTimeout(() => this.push(), retry)
        else o.onInfo({ pending: false })
      }

      sendCursor() {
        clearTimeout(this.cursorTimer)
        this.cursorTimer = window.setTimeout(() => {
          // With changes not sent yet, the cursor goes with them.
          if (this.done || sendableUpdates(this.view.state).length) return
          const sel = this.view.state.selection.main
          api.liveCursor(o.target, { session: o.session, client: o.client, version: getSyncedVersion(this.view.state), anchor: sel.anchor, head: sel.head }).catch(() => {})
        }, 250)
      }

      async pull() {
        let fails = 0
        while (!this.done) {
          let r: LivePull
          try {
            r = await api.livePull(o.target, { session: o.session, client: o.client, version: getSyncedVersion(this.view.state), rev: this.rev }, this.aborter.signal)
          } catch (e) {
            if (this.done) return
            if (e instanceof ApiError && e.status === 403) {
              o.onInfo({ canWrite: false, status: 'error', note: errorOf(e) })
              return
            }
            fails++
            o.onInfo({ offline: true })
            await sleep(Math.min(1000 * 2 ** fails, 15000))
            continue
          }
          if (this.done) return
          if (r.reset) return this.reset()
          if (r.left) return
          if (r.closing) {
            await sleep(2000) // the server is restarting
            continue
          }
          fails = 0
          if (r.updates?.length) {
            this.view.dispatch(receiveUpdates(this.view.state, r.updates.map((u) => ({ changes: ChangeSet.fromJSON(u.changes), clientID: u.clientID }))))
            if (!sendableUpdates(this.view.state).length) o.onInfo({ pending: false })
          }
          if (r.rev !== undefined) {
            this.rev = r.rev
            this.showPeople(r.people ?? [])
            o.onInfo({ offline: false, people: r.people, status: r.status, note: r.note, unsaved: r.unsaved, canWrite: r.canWrite })
          }
        }
      }
    },
  )
  return [collab({ startVersion: o.version, clientID: o.client }), plugin, peopleField, caretTheme]
}

// livePending says whether anything typed here hasn't reached the server.
export const livePending = (view: EditorView | null) => !!view && sendableUpdates(view.state).length > 0

function errorOf(e: unknown) {
  return e instanceof Error ? e.message : String(e)
}
