import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, type AccessRow, type Grant, type GrantAccess } from '../api'
import { Modal, Spinner, cx, errorText, useToast } from './ui'

type Choice = GrantAccess | 'inherit'

const accessLabel: Record<GrantAccess, string> = { none: 'No access', read: 'Read', write: 'Read & write' }

const badge: Record<GrantAccess, string> = {
  none: 'bg-slate-800 text-slate-400',
  read: 'bg-sky-950 text-sky-200',
  write: 'bg-emerald-950 text-emerald-200',
}

function where(disk: string, p: string) {
  return p ? `${disk}/${p}` : `all of ${disk}`
}

// Why a user has the access they have at this folder.
function reason(r: AccessRow, disk: string, here: string) {
  switch (r.source) {
    case 'admin':
      return 'Admin'
    case 'home':
      return 'Their home folder'
    case 'group':
      return r.from === here ? `Group “${r.group}”, set here` : `Group “${r.group}”, from ${where(disk, r.from)}`
    case 'user':
      return r.from === here ? 'Set here for them' : `Set for them on ${where(disk, r.from)}`
    default:
      return r.through ? 'Only the way to folders inside' : 'Nothing gives them access'
  }
}

// Admins: who can use this folder, and set access for groups and people here.
export default function FolderAccess({ disk, path, onClose }: { disk: string; path: string; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const eff = useQuery({ queryKey: ['folder-access', disk, path], queryFn: () => api.folderAccess(disk, path) })
  const grants = useQuery({ queryKey: ['grants', disk, path], queryFn: () => api.grants(disk, path) })
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups })
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })

  const here = (g: Grant) => g.path === path
  const current = (who: { userId?: number; groupId?: number }): Choice => {
    const g = grants.data?.find((g) => here(g) && (who.userId ? g.userId === who.userId : g.groupId === who.groupId))
    return g ? g.access : 'inherit'
  }
  const set = async (who: { userId?: number; groupId?: number }, name: string, access: Choice) => {
    try {
      await api.setGrant(who, disk, path, access)
      toast(access === 'inherit' ? `${name}: as the folder above` : `${name}: ${accessLabel[access]}`)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['folder-access'] })
    qc.invalidateQueries({ queryKey: ['grants'] })
    qc.invalidateQueries({ queryKey: ['groups'] })
    qc.invalidateQueries({ queryKey: ['users'] })
  }

  const loading = eff.isLoading || grants.isLoading || groups.isLoading || users.isLoading
  const people = (users.data ?? []).filter((u) => u.role !== 'admin' && !u.disabled)
  const inside = (grants.data ?? []).filter((g) => g.path !== path && g.path.startsWith(path ? path + '/' : ''))

  return (
    <Modal title={`Access to ${path ? path.split('/').pop() : disk}`} onClose={onClose} wide>
      <p className="-mt-2 mb-4 break-all text-xs text-slate-500">{where(disk, path)}</p>
      {loading && <Spinner className="mx-auto h-6 w-6" />}
      {eff.isError && <p className="text-red-400">{errorText(eff.error)}</p>}
      {!loading && eff.data && (
        <div className="two space-y-6">
          <section>
            <h3 className="mb-2 text-sm font-medium text-slate-300">Who can use it</h3>
            <ul className="divide-y divide-slate-800 rounded-lg border border-slate-800">
              {eff.data.map((r) => (
                <li key={r.userId} className="flex items-center gap-3 px-3 py-2 text-sm">
                  <span className="min-w-0 flex-1">
                    <span className="block truncate">{r.username}</span>
                    <span className="block text-xs text-slate-500">
                      {reason(r, disk, path)}
                      {r.access !== 'none' && r.tree !== r.access && ' · some folders inside are closed to them'}
                    </span>
                  </span>
                  <span className={cx('shrink-0 rounded px-2 py-0.5 text-xs', badge[r.access])}>{r.through && r.access === 'none' ? 'Pass through' : accessLabel[r.access]}</span>
                </li>
              ))}
            </ul>
          </section>

          <section className="tall">
            <h3 className="mb-1 text-sm font-medium text-slate-300">Set access here</h3>
            <p className="mb-3 text-xs text-slate-500">
              Covers this folder and everything in it, unless a folder inside says otherwise. “As above” follows the folder it is in; at the top of a disk, “Not set” gives nothing. A person’s own setting wins over their
              groups’.
            </p>
            {(groups.data ?? []).length > 0 && (
              <div className="mb-3 space-y-2">
                <p className="text-xs uppercase tracking-wide text-slate-500">Groups</p>
                {groups.data!.map((g) => (
                  <ChoiceRow key={g.id} label={g.name} hint={`${g.members.length} ${g.members.length === 1 ? 'person' : 'people'}`} top={!path} value={current({ groupId: g.id })} onChange={(a) => set({ groupId: g.id }, g.name, a)} />
                ))}
              </div>
            )}
            <div className="space-y-2">
              <p className="text-xs uppercase tracking-wide text-slate-500">People</p>
              {people.map((u) => (
                <ChoiceRow key={u.id} label={u.username} hint={u.groups.join(', ')} top={!path} value={current({ userId: u.id })} onChange={(a) => set({ userId: u.id }, u.username, a)} />
              ))}
              {people.length === 0 && <p className="text-sm text-slate-500">No regular users yet. Admins can always use every folder.</p>}
            </div>
          </section>

          {inside.length > 0 && (
            <section>
              <h3 className="mb-2 text-sm font-medium text-slate-300">Set on folders inside</h3>
              <ul className="space-y-1 text-sm">
                {inside.map((g) => (
                  <li key={g.id} className="flex items-center gap-2 text-slate-400">
                    <span className="min-w-0 flex-1 truncate">{g.path.slice(path ? path.length + 1 : 0)}</span>
                    <span className="shrink-0 text-xs">{g.group ? `group ${g.group}` : g.username}</span>
                    <span className={cx('shrink-0 rounded px-2 py-0.5 text-xs', badge[g.access])}>{accessLabel[g.access]}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>
      )}
    </Modal>
  )
}

function ChoiceRow({ label, hint, value, top, onChange }: { label: string; hint?: string; value: Choice; top: boolean; onChange: (a: Choice) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-lg bg-slate-950 px-3 py-2">
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm">{label}</span>
        {hint && <span className="block truncate text-xs text-slate-500">{hint}</span>}
      </span>
      <div className="flex rounded-lg border border-slate-700 text-xs" role="radiogroup" aria-label={`Access for ${label}`}>
        {(['inherit', 'none', 'read', 'write'] as const).map((a) => (
          <button
            key={a}
            role="radio"
            aria-checked={value === a}
            onClick={() => value !== a && onChange(a)}
            className={cx('px-2 py-1.5 first:rounded-l-lg last:rounded-r-lg', value === a ? 'bg-sky-700 text-white' : 'text-slate-400 hover:bg-slate-800')}
          >
            {a === 'inherit' ? (top ? 'Not set' : 'As above') : a === 'none' ? 'None' : a === 'read' ? 'Read' : 'Write'}
          </button>
        ))}
      </div>
    </div>
  )
}
