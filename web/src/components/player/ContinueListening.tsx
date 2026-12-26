import { Link } from 'react-router'
import { useListening } from '../../api/listenHooks'
import { Permission } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { CoverImage } from '../book/CoverImage'
import { ProgressBar } from '../ui/feedback'
import { formatDuration } from '../ui/format'
import { useOffline } from './offline'

/** Started audiobooks; offline also everything saved on this device. */
export function ContinueListening() {
  const { can, user } = useAuth()
  const { data, error } = useListening(can(Permission.Download))
  const { saved } = useOffline()
  const items: { mediaId: number; title: string; coverUrl: string; durationSeconds: number; positionSeconds?: number }[] = [...(data ?? [])]
  if (error || !navigator.onLine) {
    for (const { userId, book, complete } of Object.values(saved)) {
      if (userId === user.id && complete && !items.some((i) => i.mediaId === book.mediaId)) items.push(book)
    }
  }
  if (items.length === 0) return null

  return (
    <section aria-label="Continue listening" className="mb-8">
      <h2 className="mb-3 text-xl font-bold text-white">Continue listening</h2>
      <ul className="scrollbar-none flex gap-3 overflow-x-auto">
        {items.map((item) => {
          const known = item.positionSeconds !== undefined && item.durationSeconds > 0
          const left = item.durationSeconds - (item.positionSeconds ?? 0)
          return (
            <li key={item.mediaId} className="w-64 shrink-0">
              <Link to={`/listen/${item.mediaId}`} className="flex gap-3 rounded-xl bg-gray-800 p-3 ring-1 ring-gray-700 hover:ring-indigo-500">
                <span className="size-16 shrink-0 overflow-hidden rounded-md">
                  <CoverImage src={item.coverUrl} title={item.title} />
                </span>
                <span className="flex min-w-0 flex-1 flex-col justify-center gap-1.5">
                  <span className="truncate text-sm font-medium text-white">{item.title}</span>
                  {known && (
                    <>
                      <ProgressBar value={(item.positionSeconds ?? 0) / item.durationSeconds} />
                      {left > 0 && <span className="text-xs text-gray-400">{formatDuration(left)} left</span>}
                    </>
                  )}
                </span>
              </Link>
            </li>
          )
        })}
      </ul>
    </section>
  )
}
