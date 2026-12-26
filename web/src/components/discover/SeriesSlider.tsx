import { ArrowRightCircleIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import { useCuratedSeries } from '../../api/discoverHooks'
import { BookCardSkeleton } from '../book/BookCard'
import { SeriesCard } from './SeriesCard'

const ITEM = 'w-32 shrink-0 snap-start sm:w-40'

export function SeriesSlider() {
  const { data, error } = useCuratedSeries()
  // A curated row is decoration: hide it rather than show a provider failure.
  if ((!data && error) || data?.results.length === 0) return null
  return (
    <section>
      <div className="mb-1 flex items-center gap-2">
        <h2 className="text-xl font-bold text-gray-100">Series to get lost in</h2>
        <Link to="/discover/series" aria-label="See all: Series to get lost in" className="flex items-center gap-1 text-sm text-gray-400 hover:text-white">
          <ArrowRightCircleIcon className="size-5" />
          See all
        </Link>
      </div>
      {/* Padding leaves room for the hover scale inside the scroll container. */}
      <div className="scrollbar-none -mx-3 flex snap-x scroll-px-3 gap-4 overflow-x-auto px-3 py-3">
        {data
          ? data.results.map((series) => (
              <div key={series.foreignId} className={ITEM}>
                <SeriesCard series={series} />
              </div>
            ))
          : Array.from({ length: 8 }, (_, i) => (
              <div key={i} className={ITEM}>
                <BookCardSkeleton />
              </div>
            ))}
      </div>
    </section>
  )
}
