import { CheckCircleIcon, MagnifyingGlassIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import useSWR from 'swr'
import { api } from '../../../api/client'
import { MEDIA_LABELS, MEDIA_TYPES, type BookDTO, type Page } from '../../../api/types'
import { Loadable } from '../../../components/admin/Loadable'
import { Pager } from '../../../components/admin/Pager'
import { useAction } from '../../../components/admin/useAction'
import { CoverImage } from '../../../components/book/CoverImage'
import { authorNames, bookPath } from '../../../components/book/util'
import { MediaPill } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { EmptyState } from '../../../components/ui/feedback'

const PAGE_SIZE = 20

/** Monitored media without files; upgrade candidates when nothing is missing. */
function wantedTypes(book: BookDTO) {
  const monitored = MEDIA_TYPES.filter((t) => book.media[t].mediaId && book.media[t].monitored)
  const missing = monitored.filter((t) => book.media[t].status !== 'available')
  return missing.length ? missing : monitored
}

export function WantedPage() {
  const [page, setPage] = useState(1)
  const { data, error } = useSWR<Page<BookDTO>>(`wanted/missing?take=${PAGE_SIZE}&skip=${(page - 1) * PAGE_SIZE}`, { keepPreviousData: true })
  const { busy, run } = useAction()

  return (
    <Loadable data={data} error={error}>
      {({ results, total }) => (
        <>
          {results.length === 0 ? (
            <EmptyState icon={CheckCircleIcon} title="Nothing is missing" description="Every monitored book is on disk." />
          ) : (
            <ul className="divide-y divide-gray-700 rounded-xl bg-gray-800 ring-1 ring-gray-700">
              {results.map((book) => (
                <li key={book.foreignId} className="flex flex-wrap items-center gap-4 p-3">
                  <div className="aspect-[2/3] w-12 shrink-0 overflow-hidden rounded">
                    <CoverImage src={book.coverUrl} title={book.title} />
                  </div>
                  <div className="min-w-0 flex-1 basis-40">
                    <Link to={bookPath(book.foreignId)} className="line-clamp-2 font-bold text-white hover:underline">
                      {book.title}
                    </Link>
                    <p className="truncate text-sm text-gray-400">{authorNames(book)}</p>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    {wantedTypes(book).map((type) => {
                      const key = `${book.id}/${type}`
                      return (
                        <Button
                          key={type}
                          variant="secondary"
                          size="sm"
                          aria-label={`Search ${MEDIA_LABELS[type]}`}
                          loading={busy === key}
                          disabled={!!busy}
                          onClick={() => void run(key, () => api.post(`library/${book.id}/media/${type}/search`), `Searching for "${book.title}"`)}
                        >
                          <MagnifyingGlassIcon />
                          Search <MediaPill type={type} />
                        </Button>
                      )
                    })}
                  </div>
                </li>
              ))}
            </ul>
          )}
          <Pager page={page} pageSize={PAGE_SIZE} total={total} onChange={setPage} />
        </>
      )}
    </Loadable>
  )
}
