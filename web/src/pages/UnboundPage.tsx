import { BookOpenIcon, ChevronLeftIcon, ChevronRightIcon, ExclamationTriangleIcon } from '@heroicons/react/24/outline'
import type { ReactNode } from 'react'
import { Link, useParams, useSearchParams } from 'react-router'
import { errorMessage } from '../api/client'
import { useServerUnbound, useUnbound, useUnboundYears } from '../api/shelfHooks'
import { Permission, type ShelfItemDTO, type UnboundCount, type UnboundDTO } from '../api/types'
import { useAuth } from '../auth/AuthProvider'
import { CoverImage } from '../components/book/CoverImage'
import { authorNames, bookPath, publishedYear } from '../components/book/util'
import { PageHeader } from '../components/layout/PageHeader'
import { StarRating } from '../components/shelf/StarRating'
import { isImported } from '../components/shelf/util'
import { buttonClasses } from '../components/ui/Button'
import { EmptyState, Skeleton } from '../components/ui/feedback'
import { NotFoundPage } from './NotFoundPage'

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']

export function UnboundPage() {
  const year = Number(useParams().year)
  const [params, setParams] = useSearchParams()
  const manager = useAuth().can(Permission.ManageUsers)
  const server = manager && params.get('view') === 'server'
  const { data: mine, error } = useUnboundYears()
  const latest = new Date().getFullYear()
  if (!Number.isInteger(year) || year < 1 || year > latest) return <NotFoundPage />
  const search = server ? '?view=server' : ''
  // Newest first, so the neighbours are the closest years on either side.
  const older = mine?.years.find((y) => y < year)
  const newer = mine?.years.findLast((y) => y > year)

  function arrow(to: number | undefined, Icon: typeof ChevronLeftIcon) {
    return to ? (
      <Link to={`/unbound/${to}${search}`} aria-label={`Unbound ${to}`} className={buttonClasses('secondary', 'sm')}>
        <Icon />
      </Link>
    ) : (
      <span aria-hidden className={buttonClasses('secondary', 'sm', 'opacity-40')}>
        <Icon />
      </span>
    )
  }

  function content() {
    if (server) return <ServerStory key={year} year={year} />
    if (!mine) return <Loading error={error} />
    if (mine.years.includes(year)) return <Story key={year} year={year} />
    return (
      <EmptyState
        icon={BookOpenIcon}
        title={`Nothing to unbind for ${year}`}
        description="Finish, request or download a book, or import your reading history, to build an Unbound."
        action={
          <Link to="/watchlist" className={buttonClasses()}>
            Back to Watchlist
          </Link>
        }
      />
    )
  }

  return (
    <div className="mx-auto max-w-2xl">
      <PageHeader title={server ? 'Server Unbound' : `Your ${year} Unbound`}>
        {manager && (
          <div role="group" aria-label="View" className="flex rounded-md bg-gray-800 p-0.5 ring-1 ring-gray-700">
            {[false, true].map((value) => (
              <button
                key={String(value)}
                type="button"
                aria-pressed={server === value}
                onClick={() => setParams(value ? { view: 'server' } : {}, { replace: true })}
                className={`rounded px-3 py-1.5 text-sm font-medium ${server === value ? 'bg-indigo-600 text-white' : 'text-gray-300 hover:text-white'}`}
              >
                {value ? 'Server' : 'Mine'}
              </button>
            ))}
          </div>
        )}
        <div className="flex items-center gap-1">
          {arrow(older, ChevronLeftIcon)}
          <span className="w-12 text-center font-bold text-white">{year}</span>
          {arrow(newer, ChevronRightIcon)}
        </div>
      </PageHeader>
      {content()}
    </div>
  )
}

function Loading({ error }: { error: unknown }) {
  if (error) return <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load this Unbound" description={errorMessage(error)} />
  return (
    <div className="space-y-4">
      <Skeleton className="h-72 rounded-2xl" />
      <Skeleton className="h-48 rounded-2xl" />
    </div>
  )
}

function Story({ year }: { year: number }) {
  const { data, error } = useUnbound(year)
  if (!data) return <Loading error={error} />
  return <PersonalCards data={data} />
}

function PersonalCards({ data }: { data: UnboundDTO }) {
  const hours = Math.round(data.minutesListened / 60)
  const highlights: [string, ShelfItemDTO | undefined, (item: ShelfItemDTO) => ReactNode][] = [
    ['First book of the year', data.firstBook, () => null],
    ['Last book of the year', data.lastBook, () => null],
    ['Longest book', data.longestBook, length],
    ['Oldest book', data.oldestBook, (item) => publishedYear(item.book) && `Published ${publishedYear(item.book)}`],
  ]

  return (
    <div className="space-y-4">
      <Card tone="from-indigo-600 to-purple-700">
        <p className="text-sm font-semibold text-white/80">
          {data.user.username}, in {data.year} you finished
        </p>
        <Big value={data.booksFinished} label={data.booksFinished === 1 ? 'book' : 'books'} />
        <p className="text-white/80">
          {data.ebooksFinished} as ebooks · {data.audiobooksFinished} as audiobooks
        </p>
        {!!data.readerPercentile && <p className="mt-4 text-lg font-bold">You read more than {data.readerPercentile}% of readers here.</p>}
      </Card>

      {data.pagesRead > 0 && (
        <Card tone="from-sky-600 to-indigo-700">
          <p className="text-sm font-semibold text-white/80">You turned</p>
          <Big value={data.pagesRead} label="pages" />
        </Card>
      )}
      {hours > 0 && (
        <Card tone="from-purple-600 to-pink-700">
          <p className="text-sm font-semibold text-white/80">You listened for</p>
          <Big value={hours} label={hours === 1 ? 'hour' : 'hours'} />
        </Card>
      )}

      {data.booksFinished > 0 && (
        <Card>
          <Heading>Your months</Heading>
          <MonthlyChart monthly={data.monthly} />
          {data.busiestMonth && <p className="mt-3 text-sm text-gray-300">{MONTHS[data.busiestMonth - 1]} was your busiest month.</p>}
        </Card>
      )}

      <RankCard title="Top authors" items={data.topAuthors} />
      <RankCard title="Top genres" items={data.topGenres} />
      <RankCard title="Top series" items={data.topSeries} />

      {data.booksFinished > 0 && (
        <Card>
          <Heading>Highlights</Heading>
          <ul className="grid gap-4 sm:grid-cols-2">
            {highlights.map(
              ([title, item, detail]) =>
                item && (
                  <li key={title} className="flex gap-3">
                    <Cover item={item} className="w-20 shrink-0" />
                    <div className="min-w-0">
                      <p className="text-xs font-semibold tracking-wide text-indigo-400 uppercase">{title}</p>
                      <p className="line-clamp-2 font-bold text-white">{item.book.title}</p>
                      <p className="truncate text-sm text-gray-400">{authorNames(item.book)}</p>
                      <p className="text-sm text-gray-400">{detail(item)}</p>
                    </div>
                  </li>
                ),
            )}
          </ul>
        </Card>
      )}

      {!!data.favouriteBooks?.length && (
        <Card tone="from-amber-600 to-rose-700">
          <Heading>Your favourites</Heading>
          <ul className="grid grid-cols-3 gap-3 sm:grid-cols-5">
            {data.favouriteBooks.map((item) => (
              <li key={item.book.foreignId}>
                <Cover item={item} />
              </li>
            ))}
          </ul>
        </Card>
      )}

      {!!data.averageRating && (
        <Card>
          <Heading>Average rating</Heading>
          <Big value={data.averageRating.toFixed(1)} label="out of 5" />
          <StarRating value={Math.round(data.averageRating)} className="size-7" />
        </Card>
      )}

      <Card tone="from-emerald-600 to-teal-700">
        <Heading>Along the way</Heading>
        <Stats
          stats={[
            ['Added to watchlist', data.booksAddedToShelf],
            ['Requests', data.requests],
            ['Downloads', data.downloads],
          ]}
        />
      </Card>
    </div>
  )
}

function ServerStory({ year }: { year: number }) {
  const { data, error } = useServerUnbound(year, true)
  if (!data) return <Loading error={error} />
  return (
    <div className="space-y-4">
      <Card tone="from-indigo-600 to-purple-700">
        <p className="text-sm font-semibold text-white/80">In {data.year}, this server's readers finished</p>
        <Big value={data.booksFinished} label={data.booksFinished === 1 ? 'book' : 'books'} />
        <Stats
          stats={[
            ['Active readers', data.activeReaders],
            ['Added to library', data.booksAddedToLibrary],
            ['Requests', data.requests],
            ['Downloads', data.downloads],
          ]}
        />
      </Card>
      <Card>
        <Heading>Month by month</Heading>
        <MonthlyChart monthly={data.monthly} />
      </Card>
      <RankCard title="Most requested" items={data.mostRequested} />
      <RankCard title="Most downloaded" items={data.mostDownloaded} />
      <RankCard title="Top genres" items={data.topGenres} />
    </div>
  )
}

function length({ book, mediaType }: ShelfItemDTO) {
  const seconds = book.audiobook?.durationSeconds
  if (seconds && (mediaType === 'audiobook' || !book.pageCount)) return `${Math.round(seconds / 3600)} hours`
  return book.pageCount ? `${book.pageCount.toLocaleString()} pages` : null
}

/** One full-width "story" panel; tone is a gradient, plain gray without. */
function Card({ tone, children }: { tone?: string; children: ReactNode }) {
  return (
    <section
      className={`rounded-2xl p-6 text-white shadow-lg motion-safe:animate-rise sm:p-8 ${tone ? `bg-gradient-to-br ${tone}` : 'bg-gray-800 ring-1 ring-gray-700'}`}
    >
      {children}
    </section>
  )
}

const Heading = ({ children }: { children: ReactNode }) => <h2 className="mb-4 text-xl font-bold">{children}</h2>

function Big({ value, label }: { value: number | string; label: string }) {
  return (
    <p className="my-2 flex flex-wrap items-baseline gap-x-3">
      <span className="text-6xl font-black tracking-tight break-all sm:text-8xl">{value.toLocaleString()}</span>
      <span className="text-2xl font-bold text-white/80">{label}</span>
    </p>
  )
}

function Stats({ stats }: { stats: [string, number][] }) {
  return (
    <dl className="mt-4 grid grid-cols-2 gap-4 sm:grid-cols-4">
      {stats.map(([label, value]) => (
        <div key={label} className="flex flex-col-reverse">
          <dt className="text-sm text-white/80">{label}</dt>
          <dd className="text-3xl font-black">{value.toLocaleString()}</dd>
        </div>
      ))}
    </dl>
  )
}

function RankCard({ title, items }: { title: string; items: UnboundCount[] | null }) {
  if (!items?.length) return null
  return (
    <Card>
      <Heading>{title}</Heading>
      <ol className="space-y-3">
        {items.map(({ name, count }, i) => (
          <li key={name} className="flex items-baseline gap-4">
            <span className="w-6 shrink-0 text-2xl font-black text-indigo-400">{i + 1}</span>
            <span className="min-w-0 flex-1 truncate text-lg font-semibold" title={name}>
              {name}
            </span>
            <span className="text-sm text-gray-400">{count.toLocaleString()}</span>
          </li>
        ))}
      </ol>
    </Card>
  )
}

function MonthlyChart({ monthly }: { monthly: number[] }) {
  const max = Math.max(1, ...monthly)
  return (
    <ol className="flex h-44 items-stretch gap-1 sm:gap-2">
      {monthly.map((count, i) => (
        <li key={MONTHS[i]} title={`${MONTHS[i]}: ${count}`} className="flex min-w-0 flex-1 flex-col items-center gap-1 text-xs text-gray-400">
          <span className="sr-only">
            {MONTHS[i]}: {count}
          </span>
          <span aria-hidden className="flex w-full flex-1 flex-col items-center justify-end gap-1">
            {count > 0 && <span className="text-gray-200">{count}</span>}
            {/* 85% leaves room for the count above the tallest bar. */}
            <span className="w-full rounded-t bg-gradient-to-t from-indigo-600 to-purple-500" style={{ height: `${(count / max) * 85}%` }} />
          </span>
          <span aria-hidden>{MONTHS[i][0]}</span>
        </li>
      ))}
    </ol>
  )
}

function Cover({ item, className = '' }: { item: ShelfItemDTO; className?: string }) {
  const classes = `block aspect-[2/3] self-start overflow-hidden rounded-md ring-1 ring-white/20 ${className}`
  const image = <CoverImage src={item.book.coverUrl} title={item.book.title} />
  if (isImported(item.book.foreignId)) {
    return (
      <div title={item.book.title} className={classes}>
        {image}
      </div>
    )
  }
  return (
    <Link
      to={bookPath(item.book.foreignId)}
      title={item.book.title}
      className={`${classes} focus-visible:ring-2 focus-visible:ring-indigo-400 focus-visible:outline-none`}
    >
      {image}
    </Link>
  )
}
