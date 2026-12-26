import { useParams } from 'react-router'
import { useInfiniteBooks } from '../api/hooks'
import { BookGrid } from '../components/book/BookGrid'
import { PageHeader } from '../components/layout/PageHeader'
import { subjectLabel } from './subjects'

export function DiscoverSubjectPage() {
  const { subject = '' } = useParams()
  const { books, loadMore, ...grid } = useInfiniteBooks((i) => `discover/subject/${encodeURIComponent(subject)}?page=${i + 1}`)
  return (
    <>
      <PageHeader title={subjectLabel(subject)} />
      <BookGrid books={books} onLoadMore={loadMore} {...grid} />
    </>
  )
}
