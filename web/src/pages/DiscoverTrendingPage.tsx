import { useInfiniteBooks } from '../api/hooks'
import { BookGrid } from '../components/book/BookGrid'
import { PageHeader } from '../components/layout/PageHeader'

export function DiscoverTrendingPage() {
  const { books, loadMore, ...grid } = useInfiniteBooks((i) => `discover/trending?page=${i + 1}`)
  return (
    <>
      <PageHeader title="Trending" />
      <BookGrid books={books} onLoadMore={loadMore} {...grid} />
    </>
  )
}
