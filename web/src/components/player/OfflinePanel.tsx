import { ArrowDownTrayIcon, CheckCircleIcon, TrashIcon } from '@heroicons/react/24/outline'
import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import type { ListenDTO } from '../../api/listenHooks'
import { useAuth } from '../../auth/AuthProvider'
import { Button } from '../ui/Button'
import { ProgressBar } from '../ui/feedback'
import { formatBytes } from '../ui/format'
import { bookSize, offlineKey, offlineSupported, removeOffline, saveOffline, useOffline } from './offline'

/** "Save for offline" for the shown book and the list of what this device holds. */
export function OfflinePanel({ book }: { book: ListenDTO }) {
  const userId = useAuth().user.id
  const { saved, jobs } = useOffline()
  const key = offlineKey(userId, book.mediaId)
  const entry = saved[key]
  const job = jobs[key]
  const mine = Object.values(saved).filter((s) => s.userId === userId)
  const [storage, setStorage] = useState<StorageEstimate>()

  useEffect(() => {
    void navigator.storage?.estimate?.().then(setStorage)
  }, [saved])

  if (!offlineSupported) {
    return <p className="text-sm text-gray-500">Saving for offline needs a secure (HTTPS) connection.</p>
  }

  return (
    <section aria-label="Offline" className="rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-lg font-bold text-white">Offline</h2>
        {job?.running ? (
          <Button variant="secondary" size="sm" onClick={() => void removeOffline(userId, book.mediaId)}>
            Cancel
          </Button>
        ) : entry?.complete ? (
          <span className="flex items-center gap-1.5 text-sm text-green-400">
            <CheckCircleIcon className="size-5" />
            Saved on this device
          </span>
        ) : (
          <Button size="sm" onClick={() => void saveOffline(userId, book)}>
            <ArrowDownTrayIcon />
            {entry ? 'Resume saving' : 'Save for offline'} ({formatBytes(bookSize(book))})
          </Button>
        )}
      </div>

      {job && (
        <div className="mt-3">
          {job.running && (
            <>
              <ProgressBar value={job.total ? job.done / job.total : 0} />
              <p className="mt-1 text-xs text-gray-400">
                {formatBytes(job.done)} of {formatBytes(job.total)}. Keep Bookarr open.
              </p>
            </>
          )}
          {job.error && <p className="text-sm text-red-400">{job.error}</p>}
        </div>
      )}

      {mine.length > 0 && (
        <ul className="mt-4 divide-y divide-gray-700 border-t border-gray-700">
          {mine.map(({ book: other, complete }) => (
            <li key={other.mediaId} className="flex items-center gap-3 py-2">
              <Link to={`/listen/${other.mediaId}`} className="min-w-0 flex-1">
                <span className="block truncate text-sm text-gray-200">{other.title}</span>
                <span className="block text-xs text-gray-500">
                  {formatBytes(bookSize(other))}
                  {!complete && ' · incomplete'}
                </span>
              </Link>
              <Button variant="ghost" size="sm" aria-label={`Remove ${other.title} from this device`} onClick={() => void removeOffline(userId, other.mediaId)}>
                <TrashIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}

      {storage?.quota ? (
        <p className="mt-3 text-xs text-gray-500">
          {formatBytes(storage.usage ?? 0)} used of {formatBytes(storage.quota)} available to Bookarr.
        </p>
      ) : null}
    </section>
  )
}
