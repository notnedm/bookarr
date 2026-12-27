import { ExclamationTriangleIcon, PlusIcon, StarIcon } from '@heroicons/react/24/outline'
import { Fragment, useState, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { errorMessage } from '../api/client'
import { useBook } from '../api/hooks'
import { MEDIA_LABELS, MEDIA_TYPES, Permission, type MediaType } from '../api/types'
import { useAuth } from '../auth/AuthProvider'
import { ManageBook } from '../components/admin/ManageBook'
import { CollectionPanel } from '../components/book/CollectionPanel'
import { ContentPanel } from '../components/book/ContentPanel'
import { CoverImage } from '../components/book/CoverImage'
import { HideMenu } from '../components/book/HideMenu'
import { RequestModal } from '../components/book/RequestModal'
import { ShelfDetails, ShelfMenu } from '../components/shelf/ShelfMenu'
import { authorPath, isRequestable, publishedYear, seriesPath } from '../components/book/util'
import { Badge, StatusBadge } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { EmptyState, Skeleton } from '../components/ui/feedback'
import { languageName } from '../components/ui/format'
import { imageSrc } from '../lib/imageSrc'
import { subjectSlug } from './subjects'

export function BookPage() {
  const { foreignId = '' } = useParams()
  const { data: book, error } = useBook(foreignId)
  const { can } = useAuth()
  const [request, setRequest] = useState<{ open: boolean; initial?: MediaType }>({ open: false })

  if (!book) {
    if (error) return <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load this book" description={errorMessage(error)} />
    return (
      <div className="flex flex-col gap-6 pt-6 sm:flex-row">
        <Skeleton className="aspect-[2/3] w-44 rounded-lg" />
        <div className="flex-1 space-y-4">
          <Skeleton className="h-10 w-2/3" />
          <Skeleton className="h-5 w-1/3" />
          <Skeleton className="h-32" />
        </div>
      </div>
    )
  }

  const meta = [
    publishedYear(book),
    book.pageCount ? `${book.pageCount} pages` : undefined,
    book.language ? languageName(book.language) : undefined,
  ].filter(Boolean)

  const parts = book.collection ?? []
  const seriesName =
    book.series && book.seriesForeignId ? (
      <Link to={seriesPath(book.seriesForeignId)} className="font-medium text-indigo-400 hover:underline">
        {book.series}
      </Link>
    ) : (
      book.series
    )
  const seriesLine = seriesName && (
    <>
      {book.seriesPosition && `Book ${book.seriesPosition} in `}
      {seriesName}
    </>
  )

  const details: [string, ReactNode][] = [
    ['Series', seriesLine],
    ['Published', book.publishedDate],
    ['Publisher', book.publisher],
    ['Language', book.language && languageName(book.language)],
    ['ISBN-13', book.isbn13],
    ['ISBN-10', book.isbn10],
  ]

  const authors = book.authors ?? []
  const canRequest = !parts.length && can(Permission.Request) && MEDIA_TYPES.some((t) => isRequestable(book.media[t].status))

  return (
    <article className="mx-auto max-w-6xl">
      {book.coverUrl && (
        <div aria-hidden className="absolute inset-x-0 top-0 -z-10 h-[28rem] overflow-hidden">
          <img src={imageSrc(book.coverUrl)} alt="" className="size-full scale-110 object-cover opacity-30 blur-2xl" />
          <div className="absolute inset-0 bg-gradient-to-b from-gray-900/60 to-gray-900" />
        </div>
      )}

      <header className="flex flex-col items-center gap-6 pt-6 text-center sm:flex-row sm:items-end sm:text-left">
        <div className="aspect-[2/3] w-44 shrink-0 overflow-hidden rounded-lg shadow-2xl ring-1 ring-gray-700">
          <CoverImage src={book.coverUrl} title={book.title} />
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap justify-center gap-2 sm:justify-start">
            {MEDIA_TYPES.filter((t) => book.media[t].status !== 'unknown').map((type) => (
              <span key={type} className="flex items-center gap-1 text-xs text-gray-400">
                {MEDIA_LABELS[type]} <StatusBadge status={book.media[type].status} />
              </span>
            ))}
          </div>
          <h1 className="mt-2 text-3xl font-bold break-words text-white sm:text-4xl">{book.title}</h1>
          {book.subtitle && <p className="text-lg text-gray-300">{book.subtitle}</p>}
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
          {seriesLine && <p className="mt-1 text-gray-300">{seriesLine}</p>}
          <p className="mt-1 text-sm text-gray-400">{meta.join(' · ')}</p>
          {!!book.rating && (
            <p className="mt-1 flex items-center justify-center gap-1 text-sm text-gray-400 sm:justify-start">
              <StarIcon className="size-4 text-yellow-400" />
              {book.rating.toFixed(1)}
              {book.ratingCount ? ` (${book.ratingCount.toLocaleString()} ratings)` : ''}
            </p>
          )}
        </div>
        <div className="flex flex-wrap justify-center gap-2">
          <ShelfMenu book={book} />
          {canRequest && (
            <Button size="lg" onClick={() => setRequest({ open: true })}>
              <PlusIcon />
              Request
            </Button>
          )}
          <HideMenu book={book} />
        </div>
      </header>

      <ShelfDetails key={book.foreignId} book={book} />

      {parts.length > 0 && <CollectionPanel key={book.foreignId} book={book} parts={parts} />}

      <div className="mt-8 grid grid-cols-1 gap-4 md:grid-cols-2">
        {MEDIA_TYPES.map((type) => (
          <ContentPanel key={type} book={book} type={type} onRequest={(initial) => setRequest({ open: true, initial })} />
        ))}
      </div>

      <div className="mt-8 grid gap-8 lg:grid-cols-3">
        <div className="lg:col-span-2">
          <h2 className="text-xl font-bold text-white">Overview</h2>
          <p className="mt-2 whitespace-pre-line text-gray-300">{book.description || 'No description available.'}</p>
          {!!book.genres?.length && (
            <ul className="mt-4 flex flex-wrap gap-2">
              {book.genres.map((genre) => (
                <li key={genre}>
                  <Link to={`/discover/subject/${encodeURIComponent(subjectSlug(genre))}`} className="rounded-full transition hover:brightness-125">
                    <Badge>{genre}</Badge>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </div>
        <dl className="h-fit divide-y divide-gray-700 rounded-xl bg-gray-800 text-sm ring-1 ring-gray-700">
          {details
            .filter(([, value]) => value)
            .map(([label, value]) => (
              <div key={label} className="flex justify-between gap-4 px-4 py-3">
                <dt className="font-semibold text-gray-300">{label}</dt>
                <dd className="text-right text-gray-400">{value}</dd>
              </div>
            ))}
        </dl>
      </div>

      {can(Permission.ManageLibrary) && (!parts.length || book.id !== undefined) && <ManageBook key={book.foreignId} book={book} />}

      <RequestModal book={book} open={request.open} initial={request.initial} onClose={() => setRequest((r) => ({ ...r, open: false }))} />
    </article>
  )
}
