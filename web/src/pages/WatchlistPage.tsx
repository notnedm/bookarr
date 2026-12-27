import { ArrowUpTrayIcon, BookmarkIcon, ExclamationTriangleIcon, SparklesIcon } from '@heroicons/react/24/outline'
import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { errorMessage } from '../api/client'
import { useShelfCounts, useShelfList, useUnboundYears, type ShelfSort } from '../api/shelfHooks'
import type { ShelfItemDTO, ShelfStatus } from '../api/types'
import { Pager } from '../components/admin/Pager'
import { BookCard, BookCardSkeleton } from '../components/book/BookCard'
import { CoverImage } from '../components/book/CoverImage'
import { PageHeader } from '../components/layout/PageHeader'
import { ImportModal } from '../components/shelf/ImportModal'
import { ShelfButton } from '../components/shelf/ShelfButton'
import { StarRating } from '../components/shelf/StarRating'
import { SHELF_LABELS, SHELF_STATUSES, inUnboundSeason, isImported, unboundYear } from '../components/shelf/util'
import { Button, buttonClasses } from '../components/ui/Button'
import { EmptyState } from '../components/ui/feedback'
import { Select } from '../components/ui/form'
import { formatDate } from '../components/ui/format'

const PAGE_SIZE = 40
const GRID = 'grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(10rem,1fr))]'

const EMPTY: Record<ShelfStatus, [string, string]> = {
  want: ['Nothing on your list yet', 'Tap the bookmark on any book to remember it for later.'],
  reading: ['Not reading anything', 'Mark a book as Reading to keep track of it here.'],
  finished: ['No finished books yet', 'Mark books as finished to keep your reading history.'],
}

export function WatchlistPage() {
  const [params, setParams] = useSearchParams()
  const tab = SHELF_STATUSES.find((s) => s === params.get('tab')) ?? 'want'
  const sort = (params.get('sort') ?? 'updated') as ShelfSort
  const page = Math.max(1, Number(params.get('page')) || 1)
  const counts = useShelfCounts().data
  const { data, error } = useShelfList(tab, sort, PAGE_SIZE, (page - 1) * PAGE_SIZE)
  const year = unboundYear()
  // Off season nothing is fetched, so the Unbound card stays hidden.
  const years = useUnboundYears(inUnboundSeason()).data?.years
  const [importing, setImporting] = useState(false)

  function update(changes: Record<string, string>) {
    setParams(
      (current) => {
        for (const [key, value] of Object.entries(changes)) {
          if (value) current.set(key, value)
          else current.delete(key)
        }
        return current
      },
      { replace: true },
    )
  }

  // Removing the last book of the last page would otherwise strand an empty one.
  const stranded = page > 1 && data?.results.length === 0
  useEffect(() => {
    if (stranded) setParams((current) => (current.set('page', String(page - 1)), current), { replace: true })
  }, [stranded, page, setParams])

  return (
    <>
      <PageHeader title="Watchlist">
        <Button variant="secondary" onClick={() => setImporting(true)}>
          <ArrowUpTrayIcon />
          Import
        </Button>
        <Select aria-label="Sort by" value={sort} onChange={(e) => update({ sort: e.target.value, page: '' })}>
          <option value="updated">Recently updated</option>
          <option value="added">Recently added</option>
          <option value="title">Title</option>
        </Select>
      </PageHeader>

      {years?.includes(year) && (
        <Link
          to={`/unbound/${year}`}
          className="mb-6 flex items-center gap-3 rounded-xl bg-gradient-to-r from-indigo-600/30 to-purple-600/30 p-4 ring-1 ring-indigo-500/50 transition hover:ring-indigo-400"
        >
          <SparklesIcon className="size-8 shrink-0 text-indigo-300" />
          <span className="min-w-0">
            <span className="block font-bold text-white">Your {year} Unbound</span>
            <span className="block text-sm text-gray-300">Books, pages and hours from your year of reading</span>
          </span>
        </Link>
      )}

      <div role="group" aria-label="Shelf" className="scrollbar-none mb-6 flex gap-6 overflow-x-auto border-b border-gray-700">
        {SHELF_STATUSES.map((status) => (
          <button
            key={status}
            type="button"
            aria-pressed={tab === status}
            onClick={() => update({ tab: status, page: '' })}
            className={`-mb-px border-b-2 px-1 py-3 text-sm font-medium whitespace-nowrap transition ${
              tab === status ? 'border-indigo-500 text-indigo-400' : 'border-transparent text-gray-400 hover:border-gray-500 hover:text-gray-200'
            }`}
          >
            {SHELF_LABELS[status]}
            {counts && <span className="ml-2 rounded-full bg-gray-700 px-2 py-0.5 text-xs text-gray-300">{counts[status]}</span>}
          </button>
        ))}
      </div>

      {!data ? (
        error ? (
          <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load your watchlist" description={errorMessage(error)} />
        ) : (
          <div className={GRID}>
            {Array.from({ length: 12 }, (_, i) => (
              <BookCardSkeleton key={i} />
            ))}
          </div>
        )
      ) : data.results.length === 0 ? (
        <EmptyState
          icon={BookmarkIcon}
          title={EMPTY[tab][0]}
          description={EMPTY[tab][1]}
          action={
            <Link to="/" className={buttonClasses()}>
              Discover books
            </Link>
          }
        />
      ) : (
        <>
          <ul className={GRID}>
            {data.results.map((item) => (
              <li key={item.book.foreignId} className="min-w-0">
                {isImported(item.book.foreignId) ? <ImportedCard item={item} /> : <BookCard book={{ ...item.book, shelf: item }} />}
                <ShelfInfo item={item} />
              </li>
            ))}
          </ul>
          <Pager page={page} pageSize={PAGE_SIZE} total={data.total} onChange={(next) => update({ page: String(next) })} />
        </>
      )}

      <ImportModal open={importing} onClose={() => setImporting(false)} />
    </>
  )
}

/** An imported book no provider knows: there is no page to link to. */
function ImportedCard({ item }: { item: ShelfItemDTO }) {
  return (
    <div className="relative aspect-[2/3] w-full">
      <div className="size-full overflow-hidden rounded-xl ring-1 ring-gray-700">
        <CoverImage title={item.book.title} />
      </div>
      <ShelfButton book={{ ...item.book, shelf: item }} className="absolute top-1.5 right-1.5" />
    </div>
  )
}

function ShelfInfo({ item }: { item: ShelfItemDTO }) {
  const [label, date] =
    item.status === 'finished'
      ? ['Finished', item.finishedAt]
      : item.status === 'reading'
        ? ['Started', item.startedAt]
        : ['Added', item.addedAt]

  return (
    <div className="mt-2 text-xs text-gray-400">
      <p className="truncate text-sm text-gray-200" title={item.book.title}>
        {item.book.title}
      </p>
      {date && (
        <p>
          {label} {formatDate(date)}
        </p>
      )}
      {item.status === 'finished' && !!item.rating && <StarRating value={item.rating} />}
    </div>
  )
}
