import { Link, useSearchParams } from 'react-router'
import { useInfiniteBooks } from '../api/hooks'
import { BookGrid } from '../components/book/BookGrid'
import { COMICS_TABS, comicsPath } from '../components/discover/comics'
import { PageHeader } from '../components/layout/PageHeader'

export function DiscoverComicsPage() {
  const [params] = useSearchParams()
  const requested = params.get('tab')
  const tab = COMICS_TABS.find((t) => t.id === requested)?.id ?? COMICS_TABS[0].id
  const { books, loadMore, ...grid } = useInfiniteBooks((i) => `discover/comics?tab=${tab}&page=${i + 1}`)
  return (
    <>
      <PageHeader title="Comics & graphic novels" />
      {/* The tabs differ by query only, which NavLink (see ui/Tabs) cannot tell apart. */}
      <nav className="scrollbar-none mb-6 flex gap-6 overflow-x-auto border-b border-gray-700">
        {COMICS_TABS.map((t) => (
          <Link
            key={t.id}
            to={comicsPath(t.id)}
            replace
            aria-current={t.id === tab ? 'page' : undefined}
            className={`-mb-px border-b-2 px-1 py-3 text-sm font-medium whitespace-nowrap transition ${
              t.id === tab ? 'border-indigo-500 text-indigo-400' : 'border-transparent text-gray-400 hover:border-gray-500 hover:text-gray-200'
            }`}
          >
            {t.label}
          </Link>
        ))}
      </nav>
      <BookGrid books={books} onLoadMore={loadMore} {...grid} />
    </>
  )
}
