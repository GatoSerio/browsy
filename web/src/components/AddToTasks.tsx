import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router'
import { calendarsApi, tasksApi } from '../api'
import { fold } from '../lib/fold'
import { tr, trn } from '../lib/i18n'
import { COLORS } from './CalendarSettings'
import { Button, Field, LoadError, Modal, Spinner, errorText, useToast } from './ui'

const LAST = 'browsy.tasks.shopping' // the list used the last time

// Puts a shopping list into a list of tasks, to be ticked off in the shop and
// shared at home. What is there already isn't put twice.
export default function AddToTasks({ items, onClose }: { items: string[]; onClose: () => void }) {
  const q = useQuery({ queryKey: ['tasks'], queryFn: tasksApi.list })
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const [chosen, setChosen] = useState<string>()
  const [busy, setBusy] = useState(false)
  const lists = (q.data?.lists ?? []).filter((l) => l.access !== 'read')
  const only = lists.filter((l) => l.components.length === 1)
  const last = Number(localStorage.getItem(LAST))
  const list = chosen ?? String(lists.find((l) => l.id === last)?.id ?? only[0]?.id ?? 'new')

  const add = async () => {
    setBusy(true)
    try {
      const id = list === 'new' ? (await calendarsApi.create(tr('Shopping'), COLORS[1], true)).id : Number(list)
      const there = new Set(q.data!.tasks.filter((t) => t.list === id && !t.done).map((t) => fold(t.title)))
      const fresh = items.filter((x) => !there.has(fold(x)))
      if (fresh.length) await tasksApi.add(id, fresh.map((title) => ({ title })))
      localStorage.setItem(LAST, String(id))
      await Promise.all([qc.invalidateQueries({ queryKey: ['tasks'] }), qc.invalidateQueries({ queryKey: ['calendars'] })])
      toast(fresh.length ? trn(fresh.length, '{n} thing added to the list', '{n} things added to the list') : tr('It is all on the list already'), 'info', { label: tr('Open'), run: () => void navigate(`/tasks?list=${id}`) })
      onClose()
    } catch (e) {
      toast(errorText(e), 'error')
      setBusy(false)
    }
  }
  return (
    <Modal title={tr('Add to a list')} onClose={onClose}>
      {q.isError ? (
        <LoadError query={q} />
      ) : !q.data ? (
        <Spinner className="m-3" />
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault()
            void add()
          }}
          className="space-y-4"
        >
          <p className="text-read text-soft">{trn(items.length, '{n} thing you don’t have yet.', '{n} things you don’t have yet.')}</p>
          <Field label={tr('List')}>
            <select value={list} onChange={(e) => setChosen(e.target.value)} className="field w-full">
              {lists.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.name}
                </option>
              ))}
              <option value="new">{tr('A new list, “Shopping”')}</option>
            </select>
          </Field>
          <div className="flex justify-end gap-2">
            <Button type="button" onClick={onClose}>
              {tr('Cancel')}
            </Button>
            <Button type="submit" variant="primary" busy={busy} disabled={!items.length}>
              {tr('Add')}
            </Button>
          </div>
        </form>
      )}
    </Modal>
  )
}
