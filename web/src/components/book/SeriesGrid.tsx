import { RectangleStackIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import { errorMessage } from '../../api/client'
import { useLibrarySeries } from '../../api/seriesHooks'
import { MEDIA_LABELS, MEDIA_TYPES } from '../../api/types'
import { Pager } from '../admin/Pager'
import { EmptyState, ProgressBar, Skeleton } from '../ui/feedback'
import { CoverImage } from './CoverImage'
import { seriesPath } from './util'

const PAGE_SIZE = 24
const GRID = 'grid gap-4 sm:grid-cols-2 xl:grid-cols-3'

/** Library series with their availability per media type. */
export function SeriesGrid({ page, onPageChange }: { page: number; onPageChange: (page: number) => void }) {
  const { data, error } = useLibrarySeries(PAGE_SIZE, (page - 1) * PAGE_SIZE)

  if (!data) {
    if (error) return <EmptyState title="Couldn't load series" description={errorMessage(error)} />
    return (
      <div className={GRID}>
        {Array.from({ length: 6 }, (_, i) => (
          <Skeleton key={i} className="h-36 rounded-xl" />
        ))}
      </div>
    )
  }

  return (
    <>
      {data.results.length === 0 ? (
        <EmptyState icon={RectangleStackIcon} title="No series yet" description="Series appear once one of their books is in the library." />
      ) : (
        <ul className={GRID}>
          {data.results.map((series) => (
            <li key={series.foreignId}>
              <Link to={seriesPath(series.foreignId)} className="flex h-full gap-4 rounded-xl bg-gray-800 p-4 ring-1 ring-gray-700 transition hover:ring-gray-500">
                <div className="aspect-[2/3] w-20 shrink-0 self-start overflow-hidden rounded-md">
                  <CoverImage src={series.coverUrl || series.books.find((b) => b.coverUrl)?.coverUrl} title={series.name} />
                </div>
                <div className="min-w-0 flex-1">
                  <h2 className="line-clamp-2 font-bold text-white">{series.name}</h2>
                  <p className="truncate text-sm text-gray-400">{(series.authors ?? []).map((a) => a.name).join(', ')}</p>
                  <div className="mt-3 space-y-2">
                    {MEDIA_TYPES.map((type) => {
                      const stats = series.stats[type]
                      if (!stats?.total) return null
                      return (
                        <div key={type}>
                          <p className="mb-1 flex justify-between gap-2 text-xs text-gray-400">
                            <span>{MEDIA_LABELS[type]}</span>
                            <span>
                              {stats.available}/{stats.total}
                            </span>
                          </p>
                          <ProgressBar value={stats.available / stats.total} />
                        </div>
                      )
                    })}
                  </div>
                </div>
              </Link>
            </li>
          ))}
        </ul>
      )}
      <Pager page={page} pageSize={PAGE_SIZE} total={data.total} onChange={onPageChange} />
    </>
  )
}
