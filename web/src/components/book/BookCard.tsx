import { CheckIcon, ClockIcon } from '@heroicons/react/20/solid'
import { Link } from 'react-router'
import type { BookDTO } from '../../api/types'
import { ShelfButton } from '../shelf/ShelfButton'
import { MediaPill } from '../ui/Badge'
import { Skeleton } from '../ui/feedback'
import { CoverImage } from './CoverImage'
import { authorNames, bookPath, headlineStatus, publishedYear, relevantMedia } from './util'

const DOTS = {
  available: { label: 'Available', className: 'bg-green-500', Icon: CheckIcon },
  processing: { label: 'Processing', className: 'bg-indigo-500', Icon: ClockIcon },
  pending: { label: 'Pending', className: 'bg-yellow-500', Icon: ClockIcon },
}

export function BookCard({ book }: { book: BookDTO }) {
  const status = headlineStatus(book)
  const dot = status && DOTS[status]
  const year = publishedYear(book)

  return (
    // The bookmark is a sibling of the link: buttons may not nest inside anchors.
    <div className="group relative w-full transition duration-300 hover:scale-105">
      <Link
        to={bookPath(book.foreignId)}
        aria-label={[book.title, authorNames(book), dot?.label].filter(Boolean).join(', ')}
        className="group/link relative block aspect-[2/3] w-full overflow-hidden rounded-xl bg-gray-800 ring-1 ring-gray-700 transition group-hover:ring-gray-500 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none"
      >
        <CoverImage src={book.coverUrl} title={book.title} />
        <div className="absolute inset-0 flex flex-col justify-end bg-gradient-to-t from-gray-900 via-gray-900/80 to-gray-900/20 p-2.5 opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible/link:opacity-100">
          {year && <span className="text-xs font-medium text-gray-300">{year}</span>}
          <h3 className="line-clamp-3 text-sm leading-tight font-bold text-white">{book.title}</h3>
          <p className="truncate text-xs text-gray-300">{authorNames(book)}</p>
          {book.description && <p className="mt-1 line-clamp-3 text-[11px] leading-snug text-gray-400">{book.description}</p>}
        </div>
        <div className="absolute top-2 left-2 flex flex-col items-start gap-1">
          {relevantMedia(book).map((type) => (
            <MediaPill key={type} type={type} className="shadow" />
          ))}
        </div>
        {dot && (
          <span title={dot.label} className={`absolute top-2 right-2 flex size-5 items-center justify-center rounded-full text-white shadow ring-1 ring-white/30 ${dot.className}`}>
            <dot.Icon className="size-3.5" />
          </span>
        )}
      </Link>
      <ShelfButton book={book} className={`absolute right-1.5 ${dot ? 'top-9' : 'top-1.5'}`} />
    </div>
  )
}

export function BookCardSkeleton() {
  return <Skeleton className="aspect-[2/3] w-full rounded-xl" />
}
