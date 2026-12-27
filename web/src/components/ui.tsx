import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Check, LoaderCircle, X } from 'lucide-react'
import { dropOffers, say } from '../lib/dock'
import { lockScroll, openLayer } from '../lib/layers'
import { useSoftLeave } from '../lib/soft'
import { tr } from '../lib/i18n'

export function cx(...c: (string | false | null | undefined)[]) {
  return c.filter(Boolean).join(' ')
}

type BtnProps = React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'primary' | 'ghost' | 'danger' | 'default'; busy?: boolean; small?: boolean }

export function Button({ variant = 'default', small, busy, className, children, disabled, ...rest }: BtnProps) {
  const styles = {
    primary: 'bg-main hover:bg-main/85 text-white',
    danger: 'bg-bad-main hover:bg-bad-main/85 text-white',
    ghost: 'hover:bg-lift text-soft',
    default: 'bg-lift hover:bg-edge text-ink',
  }[variant]
  return (
    <button
      className={cx(
        'press inline-flex items-center justify-center gap-2 rounded-control font-medium disabled:opacity-50',
        small ? 'min-h-9 px-3 text-side' : 'min-h-11 px-4 py-2 text-read',
        styles,
        className,
      )}
      disabled={disabled || busy}
      {...rest}
    >
      {busy && <LoaderCircle className="h-4 w-4 animate-spin" />}
      {children}
    </button>
  )
}

export function IconButton({ label, className, children, ...rest }: React.ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return (
    <button
      aria-label={label}
      title={label}
      className={cx('press inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:bg-lift disabled:opacity-40', className)}
      {...rest}
    >
      {children}
    </button>
  )
}

// Whether something in a list is chosen, drawn as the tick boxes of forms are.
// What it lies in says so to screen readers.
export function Tick({ on, className }: { on: boolean; className?: string }) {
  return (
    <span aria-hidden className={cx('flex h-5 w-5 shrink-0 items-center justify-center rounded-[6px] border-[1.5px]', on ? 'border-main bg-main text-white' : 'border-faint bg-ground/60', className)}>
      {on && <Check className="h-3.5 w-3.5" strokeWidth={3.5} />}
    </span>
  )
}

export function Spinner({ className }: { className?: string }) {
  return <LoaderCircle className={cx('h-5 w-5 animate-spin text-faint', className)} />
}

// Waiting is a spinner that says what it waits for. After a few seconds it
// also says how long, and why it may take a while (hint), so nobody waits
// in front of a bare spinner without knowing whether anything is happening.
export function Waiting({ label, hint, className }: { label: string; hint?: string; className?: string }) {
  const [secs, setSecs] = useState(0)
  const [online, setOnline] = useState(() => navigator.onLine)
  useEffect(() => {
    const started = Date.now()
    const t = setInterval(() => setSecs(Math.floor((Date.now() - started) / 1000)), 1000)
    const on = () => setOnline(navigator.onLine)
    window.addEventListener('online', on)
    window.addEventListener('offline', on)
    return () => (clearInterval(t), window.removeEventListener('online', on), window.removeEventListener('offline', on))
  }, [])
  return (
    <div role="status" aria-live="polite" className={cx('flex flex-col items-center gap-3 text-center', className)}>
      <Spinner className="h-7 w-7" />
      <p className="text-read text-soft">{label}</p>
      {!online ? (
        <p className="max-w-xs text-side text-warn">{tr('This device is offline. Browsy carries on when the connection is back.')}</p>
      ) : (
        secs >= 3 && (
          <p className="max-w-xs text-side text-faint">
            {tr('Still waiting, {secs} s', { secs })}{hint ? `. ${hint}` : ''}
          </p>
        )
      )}
    </div>
  )
}

export function Input(props: React.ComponentProps<"input">) {
  return (
    <input
      {...props}
      className={cx(
        'field w-full',
        props.className,
      )}
    />
  )
}

export const selectCls = 'field'

// A bar with the actions of a long list, which stays in sight below the
// page's header.
export function ActionBar({ children }: { children: ReactNode }) {
  return <div className="sticky top-[calc(3.5rem+env(safe-area-inset-top))] z-20 -mx-4 mb-2 flex flex-wrap items-center gap-3 border-b border-lift bg-ground px-4 py-2 text-read">{children}</div>
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block">
      <span className="mb-1 block text-read text-faint">{label}</span>
      {children}
    </label>
  )
}

// A query that failed, with a way to try again.
export function LoadError({ query, className }: { query: { error: unknown; refetch: () => unknown; isFetching: boolean }; className?: string }) {
  return (
    <div className={cx('p-8 text-center text-read', className)} role="alert">
      <p className="text-bad">{errorText(query.error)}</p>
      <Button className="mt-3" busy={query.isFetching} onClick={() => query.refetch()}>
        {tr('Try again')}
      </Button>
    </div>
  )
}

// With `dirty` (something was typed), closing it other than with its own
// buttons asks first: a tap beside a form must not throw it away.
export function Modal({ title, onClose, children, wide, dirty }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean | 'full'; dirty?: boolean }) {
  const box = useRef<HTMLDivElement>(null)
  const all = useRef<HTMLDivElement>(null)
  useSoftLeave(all)
  const dialogs = useContext(DialogCtx)
  const leave = async () => {
    if (dirty && !(await dialogs.confirm({ title: tr('Discard your changes?'), message: tr('What you entered here isn’t saved yet.'), confirm: tr('Discard'), danger: true }))) return
    onClose()
  }
  useEffect(() => dropOffers(), [])
  const close = useRef(leave)
  close.current = leave
  // Where the keyboard was: it goes back there when the dialog closes.
  const [from] = useState(() => document.activeElement)
  useEffect(() => {
    const layer = openLayer()
    const unlock = lockScroll()
    const el = box.current!
    if (!el.contains(document.activeElement)) el.focus()
    const onKey = (e: KeyboardEvent) => {
      if (!layer.isTop()) return
      if (e.key === 'Escape') return close.current()
      if (e.key !== 'Tab') return
      // Tab goes round inside the dialog, not to the page behind it.
      const stops = [...el.querySelectorAll<HTMLElement>('a[href], button, input, select, textarea, [tabindex="0"]')].filter((x) => !x.matches(':disabled') && x.offsetParent)
      if (!stops.length) return e.preventDefault()
      const at = document.activeElement
      const end = e.shiftKey ? stops[0] : stops[stops.length - 1]
      if (at !== end && at !== el && el.contains(at)) return
      if (at === el && !e.shiftKey) return
      e.preventDefault()
      ;(e.shiftKey ? stops[stops.length - 1] : stops[0]).focus()
    }
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      unlock()
      layer.close()
      if (from instanceof HTMLElement && from.isConnected) from.focus({ preventScroll: true })
    }
  }, [from])
  return (
    <div ref={all} className="enter-fade fixed inset-0 z-50 flex items-end justify-center bg-black/60 sm:items-center" onMouseDown={(e) => e.target === e.currentTarget && leave()}>
      <div
        ref={box}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        className={cx(
          'window enter-window max-h-[90dvh] w-full overflow-y-auto overscroll-contain outline-none rounded-t-window border border-lift bg-raised p-4 pb-[max(1rem,env(safe-area-inset-bottom))] shadow-xl sm:rounded-window',
          wide ? 'sm:max-w-2xl' : 'sm:max-w-md',
          wide === 'full' && 'lg:max-w-5xl',
        )}
      >
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-lg font-semibold">{title}</h2>
          <IconButton label={tr('Close')} onClick={leave}>
            <X className="h-5 w-5" />
          </IconButton>
        </div>
        {children}
      </div>
    </div>
  )
}

// ---- Menus ----

// Menu is a list of actions. The first one has the keyboard: the arrows move,
// Escape or a click elsewhere closes. With `at` it opens at that point of the
// window, moved and scrolled to fit; without, where `className` places it.
export function Menu({ onClose, label, at, className, children }: { onClose: () => void; label: string; at?: { x: number; y: number }; className?: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null)
  useSoftLeave(box)
  const close = useRef(onClose)
  close.current = onClose
  const [from] = useState(() => document.activeElement)
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null)
  const x = at?.x
  const y = at?.y
  useLayoutEffect(() => {
    if (x === undefined || y === undefined) return
    const r = box.current!.getBoundingClientRect()
    setPos({ left: Math.max(8, Math.min(x, window.innerWidth - r.width - 8)), top: Math.max(8, Math.min(y, window.innerHeight - r.height - 8)) })
  }, [x, y])
  useEffect(() => {
    const layer = openLayer(true)
    const el = box.current!
    const items = () => [...el.querySelectorAll<HTMLElement>('[role=menuitem]')]
    items()[0]?.focus({ preventScroll: true })
    const onKey = (e: KeyboardEvent) => {
      if (!layer.isTop()) return
      const all = items()
      const i = all.indexOf(document.activeElement as HTMLElement)
      const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: all.length - 1 }[e.key]
      if (e.key === 'Escape' || e.key === 'Tab') {
        e.preventDefault()
        close.current()
      } else if (to !== undefined && all.length) {
        e.preventDefault()
        all[(to + all.length) % all.length].focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      layer.close()
      // Unless the action chosen put the keyboard somewhere else.
      const now = document.activeElement
      if (from instanceof HTMLElement && from.isConnected && (!now || now === document.body || el.contains(now))) from.focus({ preventScroll: true })
    }
  }, [from])
  return (
    <>
      <div className="fixed inset-0 z-40" onClick={onClose} onContextMenu={(e) => (e.preventDefault(), onClose())} />
      <div
        ref={box}
        role="menu"
        aria-label={label}
        className={cx('enter-menu z-50 overflow-y-auto overscroll-contain rounded-control border border-edge bg-raised p-1 shadow-xl', at ? 'fixed max-h-[calc(100dvh-1rem)]' : 'absolute max-h-[calc(100dvh-5rem)]', className)}
        style={at && (pos ?? { left: 0, top: 0, visibility: 'hidden' })}
      >
        {children}
      </div>
    </>
  )
}

export function MenuItem({ icon, danger, className, children, ...rest }: React.ButtonHTMLAttributes<HTMLButtonElement> & { icon?: ReactNode; danger?: boolean }) {
  return (
    <button
      role="menuitem"
      tabIndex={-1}
      className={cx('flex w-full items-center gap-3 rounded-mark px-3 py-2.5 text-left text-read outline-none hover:bg-lift focus-visible:bg-lift', danger && 'text-bad', className)}
      {...rest}
    >
      {icon}
      {children}
    </button>
  )
}

// ---- Messages ----

// Says something in the bar at the bottom: `toast('Saved')`, `toast(text, 'error')`,
// or with something to do about it, such as Undo.
export const useToast = () => say

// ---- Promise-based dialogs: `await dialogs.confirm(...)`, `await dialogs.prompt(...)` ----

type DialogState =
  | { kind: 'confirm'; title: string; message: ReactNode; confirm: string; danger?: boolean; undoable?: boolean; resolve: (v: boolean) => void }
  | { kind: 'prompt'; title: string; label: string; value: string; confirm: string; selectStem?: boolean; password?: boolean; minLength?: number; optional?: boolean; message?: ReactNode; resolve: (v: string | null) => void }

type Dialogs = {
  // Enter answers a dangerous question with Cancel, unless it can be undone.
  confirm: (o: { title: string; message: ReactNode; confirm?: string; danger?: boolean; undoable?: boolean }) => Promise<boolean>
  prompt: (o: { title: string; label: string; value?: string; confirm?: string; selectStem?: boolean; password?: boolean; minLength?: number; optional?: boolean; message?: ReactNode }) => Promise<string | null>
}

const DialogCtx = createContext<Dialogs>(null!)

export function DialogProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<DialogState | null>(null)
  const dialogs: Dialogs = {
    confirm: (o) => new Promise((resolve) => setState({ kind: 'confirm', confirm: tr('OK'), ...o, resolve })),
    prompt: (o) => new Promise((resolve) => setState({ kind: 'prompt', confirm: tr('OK'), value: '', ...o, resolve })),
  }
  const close = (v: boolean | string | null) => {
    if (!state) return
    ;(state.resolve as (x: typeof v) => void)(v)
    setState(null)
  }
  return (
    <DialogCtx.Provider value={dialogs}>
      {children}
      {state?.kind === 'confirm' && (
        <Modal title={state.title} onClose={() => close(false)}>
          <div className="mb-5 text-read text-soft">{state.message}</div>
          <div className="flex justify-end gap-2">
            <Button onClick={() => close(false)} autoFocus={state.danger && !state.undoable}>
              {tr('Cancel')}
            </Button>
            <Button variant={state.danger ? 'danger' : 'primary'} onClick={() => close(true)} autoFocus={!state.danger || state.undoable}>
              {state.confirm}
            </Button>
          </div>
        </Modal>
      )}
      {state?.kind === 'prompt' && <PromptDialog state={state} onDone={close} />}
    </DialogCtx.Provider>
  )
}

function PromptDialog({ state, onDone }: { state: Extract<DialogState, { kind: 'prompt' }>; onDone: (v: string | null) => void }) {
  const [value, setValue] = useState(state.value)
  const ref = useRef<HTMLInputElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    el.focus()
    // Select the name without its extension, like desktop file managers do.
    const dot = state.value.lastIndexOf('.')
    if (state.selectStem && dot > 0) el.setSelectionRange(0, dot)
    else el.select()
  }, [state.value, state.selectStem])
  return (
    <Modal title={state.title} onClose={() => onDone(null)}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          // Passwords are taken as typed, spaces included.
          if (value.trim() || state.optional) onDone(state.password ? value : value.trim())
        }}
      >
        {state.message && <div className="mb-3 text-read text-soft">{state.message}</div>}
        <Field label={state.label}>
          <Input
            ref={ref}
            type={state.password ? 'password' : 'text'}
            autoComplete={state.password ? 'current-password' : 'off'}
            value={value}
            onChange={(e) => setValue(e.target.value)}
            minLength={state.minLength}
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
          />
        </Field>
        <div className="mt-5 flex justify-end gap-2">
          <Button type="button" onClick={() => onDone(null)}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" disabled={!value.trim() && !state.optional}>
            {state.confirm}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

export const useDialogs = () => useContext(DialogCtx)

export function errorText(e: unknown) {
  return e instanceof Error ? e.message : String(e)
}
