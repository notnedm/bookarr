import { BookOpenIcon, ExclamationTriangleIcon } from '@heroicons/react/24/outline'
import { useEffect, useRef, type ReactNode } from 'react'
import type { BookDTO } from '../../api/types'
import { Button } from '../ui/Button'
import { EmptyState } from '../ui/feedback'
import { BookCard, BookCardSkeleton } from './BookCard'

interface BookGridProps {
  books: BookDTO[]
  isLoading: boolean
  isLoadingMore?: boolean
  hasMore?: boolean
  onLoadMore?: () => void
  error?: Error
  empty?: ReactNode
}

const GRID = 'grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(10rem,1fr))]'

export function BookGrid({ books, isLoading, isLoadingMore, hasMore, onLoadMore, error, empty }: BookGridProps) {
  const sentinel = useRef<HTMLDivElement>(null)

  // Load the next page as the button nears the viewport. Re-observing after each
  // page also covers screens tall enough to keep it visible.
  useEffect(() => {
    const node = sentinel.current
    if (!node || !hasMore || isLoadingMore || error || !onLoadMore) return
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting) {
          observer.disconnect()
          onLoadMore()
        }
      },
      { rootMargin: '400px' },
    )
    observer.observe(node)
    return () => observer.disconnect()
  }, [hasMore, isLoadingMore, error, onLoadMore, books.length])

  if (!isLoading && books.length === 0) {
    if (error) return <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load books" description={error.message} />
    return <>{empty ?? <EmptyState icon={BookOpenIcon} title="No books found" />}</>
  }

  return (
    <>
      <div className={GRID}>
        {books.map((book) => (
          <BookCard key={book.foreignId} book={book} />
        ))}
        {(isLoading || isLoadingMore) && Array.from({ length: 12 }, (_, i) => <BookCardSkeleton key={i} />)}
      </div>
      {error && <p className="mt-4 text-center text-sm text-red-400">{error.message}</p>}
      {hasMore && (
        <div ref={sentinel} className="mt-6 flex justify-center">
          <Button variant="secondary" loading={isLoadingMore} onClick={onLoadMore}>
            Load more
          </Button>
        </div>
      )}
    </>
  )
}
