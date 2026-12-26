import { ExclamationTriangleIcon } from '@heroicons/react/24/outline'
import { errorMessage } from '../api/client'
import { useCuratedSeries } from '../api/discoverHooks'
import { BookCardSkeleton } from '../components/book/BookCard'
import { SeriesCard } from '../components/discover/SeriesCard'
import { PageHeader } from '../components/layout/PageHeader'
import { EmptyState } from '../components/ui/feedback'

export function DiscoverSeriesPage() {
  const { data, error } = useCuratedSeries()
  return (
    <>
      <PageHeader title="Series to get lost in" />
      {!data && error ? (
        <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load series" description={errorMessage(error)} />
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(10rem,1fr))]">
          {data
            ? data.results.map((series) => <SeriesCard key={series.foreignId} series={series} />)
            : Array.from({ length: 12 }, (_, i) => <BookCardSkeleton key={i} />)}
        </div>
      )}
    </>
  )
}
