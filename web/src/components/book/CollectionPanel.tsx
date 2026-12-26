import { PlusIcon, RectangleStackIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { useCollectionBooks } from '../../api/seriesHooks'
import { MEDIA_LABELS, MEDIA_TYPES, Permission, type BookDTO, type WorkRef } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { StatusBadge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { BatchRequestModal } from './BatchRequestModal'
import { CoverImage } from './CoverImage'
import { bookPath, isRequestable } from './util'

/** The books inside an omnibus or box set edition; they are requested individually. */
export function CollectionPanel({ book, parts }: { book: BookDTO; parts: WorkRef[] }) {
  const { can } = useAuth()
  const { data, isLoading } = useCollectionBooks(book.foreignId, parts)
  const [open, setOpen] = useState(false)

  const items = parts.map((part, i) => ({ ...part, media: data?.[i]?.media }))
  const requestable = items.some((item) => !item.media || MEDIA_TYPES.some((t) => isRequestable(item.media![t].status)))

  return (
    <section aria-label="Books in this edition" className="mt-8 rounded-xl bg-indigo-950/40 p-5 ring-1 ring-indigo-500/50">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-xl font-bold text-white">
            <RectangleStackIcon className="size-6 text-indigo-400" />
            This edition contains {parts.length} books
          </h2>
          <p className="mt-1 text-sm text-gray-400">Request the books individually. A single download may cover all of them.</p>
        </div>
        {can(Permission.Request) && requestable && (
          <Button onClick={() => setOpen(true)} disabled={isLoading}>
            <PlusIcon />
            Request all
          </Button>
        )}
      </div>
      <ul className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {items.map((part) => (
          <li key={part.foreignId}>
            <Link to={bookPath(part.foreignId)} className="flex h-full gap-3 rounded-lg bg-gray-800 p-3 ring-1 ring-gray-700 transition hover:ring-gray-500">
              <div className="aspect-[2/3] w-14 shrink-0 self-start overflow-hidden rounded-md">
                <CoverImage src={part.coverUrl} title={part.title} />
              </div>
              <div className="min-w-0 flex-1">
                {part.position && <p className="text-xs font-medium text-indigo-400">#{part.position}</p>}
                <p className="line-clamp-2 font-semibold text-white">{part.title}</p>
                <div className="mt-1 space-y-1">
                  {MEDIA_TYPES.filter((t) => part.media && part.media[t].status !== 'unknown').map((type) => (
                    <p key={type} className="flex items-center gap-1 text-xs text-gray-400">
                      {MEDIA_LABELS[type]} <StatusBadge status={part.media![type].status} />
                    </p>
                  ))}
                </div>
              </div>
            </Link>
          </li>
        ))}
      </ul>
      <BatchRequestModal title="Request all books" items={items} open={open} onClose={() => setOpen(false)} />
    </section>
  )
}
