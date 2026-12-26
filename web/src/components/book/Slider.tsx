import { ArrowRightCircleIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import type { BookDTO } from '../../api/types'
import { BookCard, BookCardSkeleton } from './BookCard'

interface SliderProps {
  title: string
  /** "See all" destination. */
  href?: string
  books?: BookDTO[]
  isLoading: boolean
  error?: Error
  emptyMessage?: string
}

const ITEM = 'w-32 shrink-0 snap-start sm:w-40'

export function Slider({ title, href, books, isLoading, error, emptyMessage = 'Nothing here yet.' }: SliderProps) {
  return (
    <section>
      <div className="mb-1 flex items-center gap-2">
        <h2 className="text-xl font-bold text-gray-100">{title}</h2>
        {href && (
          <Link to={href} aria-label={`See all: ${title}`} className="flex items-center gap-1 text-sm text-gray-400 hover:text-white">
            <ArrowRightCircleIcon className="size-5" />
            See all
          </Link>
        )}
      </div>
      {isLoading ? (
        <div className="flex gap-4 overflow-hidden py-3">
          {Array.from({ length: 8 }, (_, i) => (
            <div key={i} className={ITEM}>
              <BookCardSkeleton />
            </div>
          ))}
        </div>
      ) : books?.length ? (
        // Padding leaves room for the hover scale inside the scroll container.
        <div className="scrollbar-none -mx-3 flex snap-x scroll-px-3 gap-4 overflow-x-auto px-3 py-3">
          {books.map((book) => (
            <div key={book.foreignId} className={ITEM}>
              <BookCard book={book} />
            </div>
          ))}
        </div>
      ) : (
        <p className="my-3 rounded-xl border border-dashed border-gray-700 px-4 py-8 text-center text-sm text-gray-500">
          {error ? `Couldn't load: ${error.message}` : emptyMessage}
        </p>
      )}
    </section>
  )
}
