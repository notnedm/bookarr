import { PlusIcon } from '@heroicons/react/24/outline'
import { useState, type FormEvent, type ReactNode } from 'react'
import { api } from '../../api/client'
import type { Protocol } from '../../api/types'
import { Badge, ProtocolPill } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Toggle } from '../ui/form'
import { ConfirmDialog, Modal } from '../ui/Modal'
import { Loadable } from './Loadable'
import { useAction } from './useAction'

interface Service {
  id: number
  name: string
  kind: string
  enabled: boolean
  priority: number
}

interface ServicesProps<T extends Service> {
  title: string
  /** Singular noun, e.g. "indexer". */
  noun: string
  /** API collection path. */
  path: string
  data: T[] | undefined
  error: unknown
  empty: T
  summary: (item: T) => string
  protocol: (item: T) => Protocol
  fields: (value: T, set: (patch: Partial<T>) => void) => ReactNode
  /** Items owned by something else: badged and not deletable. */
  managed?: (item: T) => Managed<T> | undefined
}

interface Managed<T> {
  badge: string
  /** Tooltip on the badge. */
  badgeTitle?: string
  note: string
  /** The editable subset of the form; without it the item cannot be edited. */
  fields?: (value: T, set: (patch: Partial<T>) => void) => ReactNode
}

/** Tile list with add/edit modal, test, enable toggle and delete. */
export function Services<T extends Service>({ title, noun, path, data, error, empty, summary, protocol, fields, managed }: ServicesProps<T>) {
  const [editing, setEditing] = useState<T>()
  const [removing, setRemoving] = useState<T>()
  const { busy, run } = useAction()

  return (
    <section className="py-6">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-xl font-bold text-white">{title}</h2>
        <Button onClick={() => setEditing(empty)}>
          <PlusIcon />
          Add {noun}
        </Button>
      </div>
      <Loadable data={data} error={error}>
        {(items) =>
          items.length === 0 ? (
            <p className="mt-3 text-sm text-yellow-300">No {noun} configured yet.</p>
          ) : (
            <ul className="mt-4 grid gap-4 sm:grid-cols-2">
              {items.map((item) => {
                const owner = managed?.(item)
                return (
                  <li key={item.id} className="flex flex-col gap-3 rounded-xl bg-gray-800 p-4 ring-1 ring-gray-700">
                    <div className="flex items-center gap-2">
                      <h3 className="min-w-0 flex-1 truncate font-bold text-white">{item.name}</h3>
                      <Badge color="indigo">{item.kind}</Badge>
                      <ProtocolPill protocol={protocol(item)} />
                      {owner && (
                        <span className="inline-flex" title={owner.badgeTitle}>
                          <Badge color="yellow">{owner.badge}</Badge>
                        </span>
                      )}
                      <Toggle
                        label={`Enable ${item.name}`}
                        checked={item.enabled}
                        disabled={!!busy}
                        onChange={(enabled) => void run(`toggle${item.id}`, () => api.put(`${path}/${item.id}`, { ...item, enabled }), enabled ? 'Enabled' : 'Disabled')}
                      />
                    </div>
                    <p className="truncate text-xs text-gray-400">
                      {summary(item)} · Priority {item.priority}
                    </p>
                    {owner && !owner.fields && <p className="text-xs text-gray-500">{owner.note}</p>}
                    <div className="mt-auto flex justify-end gap-2">
                      <Button
                        variant="secondary"
                        size="sm"
                        loading={busy === `test${item.id}`}
                        disabled={!!busy}
                        onClick={() => void run(`test${item.id}`, () => api.post(`${path}/test`, item), `${item.name} works`, false)}
                      >
                        Test
                      </Button>
                      {(!owner || owner.fields) && (
                        <Button variant="secondary" size="sm" onClick={() => setEditing(item)}>
                          Edit
                        </Button>
                      )}
                      {!owner && (
                        <Button variant="danger" size="sm" onClick={() => setRemoving(item)}>
                          Delete
                        </Button>
                      )}
                    </div>
                  </li>
                )
              })}
            </ul>
          )
        }
      </Loadable>

      <Modal open={!!editing} onClose={() => setEditing(undefined)} title={`${editing?.id ? 'Edit' : 'Add'} ${noun}`} size="lg">
        {editing && (
          <ServiceForm initial={editing} path={path} fields={managed?.(editing)?.fields ?? fields} note={managed?.(editing)?.note} onDone={() => setEditing(undefined)} />
        )}
      </Modal>
      <ConfirmDialog
        open={!!removing}
        title={`Delete ${noun}`}
        message={`Delete "${removing?.name ?? ''}"?`}
        confirmLabel="Delete"
        loading={busy === 'delete'}
        onClose={() => setRemoving(undefined)}
        onConfirm={async () => {
          if (removing && (await run('delete', () => api.del(`${path}/${removing.id}`), 'Deleted'))) setRemoving(undefined)
        }}
      />
    </section>
  )
}

interface ServiceFormProps<T extends Service> {
  initial: T
  path: string
  fields: ServicesProps<T>['fields']
  note?: string
  onDone: () => void
}

function ServiceForm<T extends Service>({ initial, path, fields, note, onDone }: ServiceFormProps<T>) {
  const [value, setValue] = useState(initial)
  const { busy, run } = useAction()

  async function submit(event: FormEvent) {
    event.preventDefault()
    const call = () => (value.id ? api.put(`${path}/${value.id}`, value) : api.post(path, value))
    if (await run('save', call, 'Saved')) onDone()
  }

  return (
    <form onSubmit={submit}>
      {note && <p className="mb-4 text-sm text-yellow-300">{note}</p>}
      <div className="grid gap-4 sm:grid-cols-2">{fields(value, (patch) => setValue((v) => ({ ...v, ...patch })))}</div>
      <div className="mt-6 flex flex-wrap justify-end gap-2">
        <Button variant="secondary" onClick={onDone}>
          Cancel
        </Button>
        <Button variant="secondary" loading={busy === 'test'} disabled={!!busy} onClick={() => void run('test', () => api.post(`${path}/test`, value), 'Connection successful', false)}>
          Test
        </Button>
        <Button type="submit" loading={busy === 'save'} disabled={!!busy}>
          Save
        </Button>
      </div>
    </form>
  )
}
