import { ExclamationTriangleIcon, MagnifyingGlassIcon, PlusIcon, UserIcon } from '@heroicons/react/24/outline'
import { Fragment, useState } from 'react'
import { Link, useParams } from 'react-router'
import { setSeriesExclusions } from '../api/bookHooks'
import { api, errorMessage } from '../api/client'
import { providerIds } from '../api/providerIds'
import { useSeries } from '../api/seriesHooks'
import { MEDIA_LABELS, MEDIA_TYPES, Permission, type MediaType } from '../api/types'
import { useAuth } from '../auth/AuthProvider'
import { AddDownloadButton } from '../components/admin/AddDownloadModal'
import { ReleasesModal } from '../components/admin/ReleasesModal'
import { useAction } from '../components/admin/useAction'
import { BatchRequestModal } from '../components/book/BatchRequestModal'
import { BookCard } from '../components/book/BookCard'
import { CoverImage } from '../components/book/CoverImage'
import { authorPath, isRequestable } from '../components/book/util'
import { Badge, MediaPill } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { EmptyState, Skeleton } from '../components/ui/feedback'
import { imageSrc } from '../lib/imageSrc'

export function SeriesPage() {
  const { foreignId = '' } = useParams()
  const { data: series, error } = useSeries(foreignId)
  const { can } = useAuth()
  const [requesting, setRequesting] = useState(false)
  const { busy, run } = useAction()

  if (!series) {
    if (error) return <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load this series" description={errorMessage(error)} />
    return (
      <div className="space-y-4 pt-6">
        <Skeleton className="h-10 w-2/3" />
        <Skeleton className="h-5 w-1/3" />
        <Skeleton className="h-72" />
      </div>
    )
  }

  const cover = series.coverUrl || series.books.find((b) => b.coverUrl)?.coverUrl
  // Omnibus editions listed in a series are never requested themselves.
  const items = series.books
    .filter((b) => !b.collection?.length)
    .map((b) => ({
      foreignId: b.foreignId,
      providerIds: providerIds(b),
      title: b.title,
      position: b.seriesPosition,
      media: b.media,
      excluded: b.excluded,
    }))
  const canRequest = can(Permission.Request) && items.some((b) => MEDIA_TYPES.some((t) => isRequestable(b.media[t].status)))
  const authors = series.authors ?? []

  return (
    <article className="mx-auto max-w-6xl">
      {cover && (
        <div aria-hidden className="absolute inset-x-0 top-0 -z-10 h-[28rem] overflow-hidden">
          <img src={imageSrc(cover)} alt="" className="size-full scale-110 object-cover opacity-30 blur-2xl" />
          <div className="absolute inset-0 bg-gradient-to-b from-gray-900/60 to-gray-900" />
        </div>
      )}

      <header className="flex flex-col items-center gap-6 pt-6 text-center sm:flex-row sm:items-end sm:text-left">
        <div className="aspect-[2/3] w-44 shrink-0 overflow-hidden rounded-lg shadow-2xl ring-1 ring-gray-700">
          <CoverImage src={cover} title={series.name} />
        </div>
        <div className="min-w-0 flex-1">
          <p className="text-sm font-medium text-indigo-400">Series · {series.books.length} books</p>
          <h1 className="mt-1 text-3xl font-bold break-words text-white sm:text-4xl">{series.name}</h1>
          <p className="mt-1 text-gray-300">
            {authors.map((author, i) => (
              <Fragment key={author.foreignId ?? author.name}>
                {i > 0 && ', '}
                {author.foreignId ? (
                  <Link to={authorPath(author.foreignId)} className="font-medium hover:text-indigo-400 hover:underline">
                    {author.name}
                  </Link>
                ) : (
                  author.name
                )}
              </Fragment>
            ))}
          </p>
          <div className="mt-3 flex flex-wrap justify-center gap-2 sm:justify-start">
            {MEDIA_TYPES.map((type) => {
              const stats = series.stats[type]
              if (!stats?.total) return null
              return (
                <Badge key={type} color={stats.available === stats.total ? 'green' : 'gray'}>
                  {stats.available}/{stats.total} {MEDIA_LABELS[type].toLowerCase()}s available
                </Badge>
              )
            })}
          </div>
        </div>
        {canRequest && (
          <Button size="lg" onClick={() => setRequesting(true)}>
            <PlusIcon />
            Request series
          </Button>
        )}
      </header>

      {series.description && <p className="mt-8 whitespace-pre-line text-gray-300">{series.description}</p>}

      {series.books.length === 0 ? (
        <EmptyState title="No books found in this series" />
      ) : (
        <ol className="mt-8 grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(10rem,1fr))]">
          {series.books.map((book) => (
            <li key={book.foreignId} className="min-w-0">
              <div className="mb-2 flex items-center gap-2">
                <Badge color="indigo">{book.seriesPosition ? `#${book.seriesPosition}` : '–'}</Badge>
                <span className="truncate text-sm text-gray-300" title={book.title}>
                  {book.title}
                </span>
              </div>
              <div className={book.excluded ? 'opacity-40' : undefined}>
                <BookCard book={book} />
              </div>
              {(book.excluded || can(Permission.ManageLibrary)) && (
                <div className="mt-2 flex flex-wrap items-center justify-between gap-1">
                  {book.excluded ? <Badge>Excluded</Badge> : <span />}
                  {can(Permission.ManageLibrary) && (
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={`${book.excluded ? 'Include' : 'Exclude'} ${book.title}`}
                      loading={busy === book.foreignId}
                      disabled={!!busy}
                      onClick={() =>
                        void run(
                          book.foreignId,
                          () => setSeriesExclusions(series.foreignId, [book.foreignId], !book.excluded),
                          book.excluded ? 'Book included in the series' : 'Book excluded from the series',
                        )
                      }
                    >
                      {book.excluded ? 'Include' : 'Exclude'}
                    </Button>
                  )}
                </div>
              )}
            </li>
          ))}
        </ol>
      )}

      {series.id !== undefined && can(Permission.ManageLibrary) && (
        <section className="mt-8">
          <h2 className="mb-3 text-xl font-bold text-white">Manage</h2>
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            {MEDIA_TYPES.map((type) => (
              <SeriesMedia key={type} seriesId={series.id!} type={type} />
            ))}
          </div>
        </section>
      )}

      <BatchRequestModal
        title="Request series"
        seriesForeignId={series.foreignId}
        items={items}
        open={requesting}
        onClose={() => setRequesting(false)}
      />
    </article>
  )
}

function SeriesMedia({ seriesId, type }: { seriesId: number; type: MediaType }) {
  const { busy, run } = useAction()
  const [interactive, setInteractive] = useState(false)
  const path = `library/series/${seriesId}/media/${type}`

  return (
    <div className="space-y-3 rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
      <h3 className="flex items-center gap-2 font-bold text-white">
        {MEDIA_LABELS[type]}
        <MediaPill type={type} />
      </h3>
      <div className="flex flex-wrap gap-2">
        <Button size="sm" loading={!!busy} onClick={() => void run('search', () => api.post(`${path}/search`), 'Series search started')}>
          <MagnifyingGlassIcon />
          Automatic series search
        </Button>
        <Button size="sm" variant="secondary" onClick={() => setInteractive(true)}>
          <UserIcon />
          Search for packs
        </Button>
        <AddDownloadButton path={path} type={type} />
      </div>
      <ReleasesModal path={path} type={type} open={interactive} onClose={() => setInteractive(false)} />
    </div>
  )
}
