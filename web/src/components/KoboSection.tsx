import { useState, type FormEvent } from 'react'
import { DeviceTabletIcon, TrashIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import useSWR from 'swr'
import { api, errorMessage } from '../api/client'
import { Permission, type KoboDevice, type KoboDeviceCreated } from '../api/types'
import { useAuth } from '../auth/AuthProvider'
import { copyText } from '../lib/copyText'
import { useAction } from './admin/useAction'
import { Button } from './ui/Button'
import { formatDate } from './ui/format'
import { TextInput, Toggle } from './ui/form'
import { ConfirmDialog } from './ui/Modal'
import { useToast } from './ui/Toast'

/** The signed-in user's Kobo e-readers. */
export function KoboSection() {
  const toast = useToast()
  const { can } = useAuth()
  const { data, error } = useSWR<KoboDevice[]>('kobo/devices')
  const { busy, run } = useAction()
  const [name, setName] = useState('')
  /** Holds the device's token, which the server cannot show again. */
  const [added, setAdded] = useState<KoboDeviceCreated>()
  const [removing, setRemoving] = useState<KoboDevice>()
  const line = added && `api_endpoint=${added.apiEndpoint}`
  const address = added?.apiEndpoint.replace(/\/kobo\/[^/]*$/, '')

  async function add(event: FormEvent) {
    event.preventDefault()
    await run('add', async () => {
      setAdded(await api.post<KoboDeviceCreated>('kobo/devices', { name }))
      setName('')
    })
  }

  async function copy(value: string) {
    try {
      await copyText(value)
      toast.success('Line copied')
    } catch {
      toast.error('Copy failed. Select the line and copy it manually.')
    }
  }

  async function keepFinished(device: KoboDevice, keep: boolean) {
    await run(
      `keep-${device.id}`,
      () => api.put(`kobo/devices/${device.id}`, { keepFinished: keep }),
      keep ? 'Finished books stay on the Kobo' : 'Finished books leave the Kobo at its next sync',
    )
  }

  async function remove(device: KoboDevice) {
    await run('remove', () => api.del(`kobo/devices/${device.id}`), 'Device removed')
    if (added?.id === device.id) setAdded(undefined)
    setRemoving(undefined)
  }

  return (
    <section className="mb-8 rounded-xl bg-gray-800 p-6 ring-1 ring-gray-700">
      <h2 className="text-xl font-bold text-white">Kobo sync</h2>
      <p className="mt-1 text-sm text-gray-400">
        A Kobo syncs the books on your{' '}
        <Link to="/watchlist" className="text-indigo-400 underline hover:text-indigo-300">
          watchlist
        </Link>{' '}
        under Want to read or Reading, over Wi-Fi with its own Sync button. Books you take off the list leave the Kobo at its next sync,
        and so do books you finish unless Keep finished is on. Add a device, then set one line in its configuration file over USB.
      </p>
      <form onSubmit={add} className="mt-4 flex max-w-md gap-2 text-sm">
        <TextInput aria-label="Device name" placeholder="Device name" required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
        <Button type="submit" className="shrink-0 whitespace-nowrap" loading={busy === 'add'} disabled={!name.trim()}>
          Add device
        </Button>
      </form>
      {added && line && (
        <div role="status" className="mt-4 rounded-lg bg-gray-900 p-4 text-sm ring-1 ring-gray-700">
          <p className="mb-3 text-gray-300">
            Your Kobo will connect to <strong className="break-all text-white">{address}</strong>, so it must be able to reach that address.
            {can(Permission.ManageSettings) && (
              <>
                {' '}
                To change it, set the{' '}
                <Link to="/settings/general" className="text-indigo-400 underline hover:text-indigo-300">
                  Application URL
                </Link>{' '}
                and add the device again.
              </>
            )}
          </p>
          {address?.startsWith('http://') && (
            <p className="mb-3 text-amber-300">
              This address is not encrypted: the secret in the line below can be read on the network. Use HTTPS outside your home network.
            </p>
          )}
          <ol className="list-decimal space-y-1 pl-5 text-gray-300">
            <li>
              Connect the Kobo over USB and open <code>.kobo/Kobo/Kobo eReader.conf</code>.
            </li>
            <li>
              Under <code>[OneStoreServices]</code>, replace the <code>api_endpoint</code> line with the line below. Keep a copy of the old line: the
              Kobo Store stops working until you put it back.
            </li>
            <li>Eject the Kobo and press Sync.</li>
          </ol>
          <code className="mt-3 block rounded bg-gray-950 p-3 break-all text-indigo-300 select-all">{line}</code>
          <p className="mt-2 text-gray-400">Copy it now: it is not shown again. It gives access to your library, so keep it private.</p>
          <Button variant="secondary" className="mt-3" onClick={() => void copy(line)}>
            Copy line
          </Button>
        </div>
      )}
      {!data ? (
        <p className="mt-4 text-sm text-gray-400">{error ? errorMessage(error) : 'Loading…'}</p>
      ) : (
        data.length > 0 && (
          <ul className="mt-4 divide-y divide-gray-700 border-t border-gray-700">
            {data.map((device) => (
              <li key={device.id} className="flex flex-wrap items-center gap-3 py-3">
                <DeviceTabletIcon aria-hidden className="size-6 shrink-0 text-gray-400" />
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium text-white">{device.name}</p>
                  <p className="text-sm text-gray-400">
                    {device.lastSyncAt ? `Last synced ${formatDate(device.lastSyncAt)}` : 'Not synced yet'}
                  </p>
                </div>
                <span className="flex shrink-0 items-center gap-2 text-sm text-gray-300">
                  <span aria-hidden>Keep finished</span>
                  <Toggle
                    checked={device.keepFinished}
                    label={`Keep finished books on ${device.name}`}
                    disabled={busy === `keep-${device.id}`}
                    onChange={(keep) => void keepFinished(device, keep)}
                  />
                </span>
                <Button variant="secondary" aria-label={`Remove ${device.name}`} onClick={() => setRemoving(device)}>
                  <TrashIcon />
                  Remove
                </Button>
              </li>
            ))}
          </ul>
        )
      )}
      <ConfirmDialog
        open={!!removing}
        title="Remove device"
        message={`${removing?.name ?? 'The device'} will stop syncing. Books already on it stay there.`}
        confirmLabel="Remove"
        loading={busy === 'remove'}
        onConfirm={() => removing && void remove(removing)}
        onClose={() => setRemoving(undefined)}
      />
    </section>
  )
}
