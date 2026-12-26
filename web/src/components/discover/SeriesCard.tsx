import { Link } from 'react-router'
import type { CuratedSeries } from '../../api/discoverHooks'
import { CoverImage } from '../book/CoverImage'
import { authorPath, seriesPath } from '../book/util'

export function SeriesCard({ series }: { series: CuratedSeries }) {
  // Author pages list at most 100 works.
  const count = series.kind === 'author' && series.bookCount >= 100 ? '100+' : series.bookCount
  const authors = series.authors.map((a) => a.name).join(', ')
  return (
    <Link
      to={series.kind === 'author' ? authorPath(series.foreignId) : seriesPath(series.foreignId)}
      className="group block rounded-xl transition duration-300 hover:scale-105 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none"
    >
      <div className="aspect-[2/3] overflow-hidden rounded-xl bg-gray-800 ring-1 ring-gray-700 transition group-hover:ring-gray-500">
        <CoverImage src={series.coverUrl} title={series.name} />
      </div>
      <h3 className="mt-2 line-clamp-2 text-sm leading-tight font-bold text-gray-100">{series.name}</h3>
      {/* An author collection is already named after its author. */}
      {series.kind === 'series' && <p className="truncate text-xs text-gray-400">{authors}</p>}
      <p className="text-xs text-gray-500">{count} books</p>
    </Link>
  )
}
