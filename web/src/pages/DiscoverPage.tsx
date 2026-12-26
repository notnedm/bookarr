import { useMemo } from 'react'
import { useBooks, useRequests } from '../api/hooks'
import { SetupBanner } from '../components/admin/SetupBanner'
import { Slider } from '../components/book/Slider'
import { WrappedBanner } from '../components/shelf/WrappedBanner'
import { SUBJECTS, subjectLabel } from './subjects'

function BookSlider({ title, path, href, emptyMessage }: { title: string; path: string; href?: string; emptyMessage?: string }) {
  const { data, error, isLoading } = useBooks(path)
  return <Slider title={title} href={href} books={data?.results} isLoading={isLoading} error={error} emptyMessage={emptyMessage} />
}

function RecentRequests() {
  const { data, error, isLoading } = useRequests({ take: 20 })
  // Ebook and audiobook requests for one book share a card.
  const books = useMemo(() => data && [...new Map(data.results.map((r) => [r.book.foreignId, r.book])).values()], [data])
  return <Slider title="Recent Requests" href="/requests" books={books} isLoading={isLoading} error={error} emptyMessage="No requests yet." />
}

export function DiscoverPage() {
  return (
    <div className="space-y-6">
      <SetupBanner />
      <WrappedBanner />
      <BookSlider title="Recently Added" path="discover/recently-added" href="/library?sort=added" emptyMessage="Nothing in the library yet." />
      <RecentRequests />
      <BookSlider title="Trending" path="discover/trending?page=1" href="/discover/trending" />
      {SUBJECTS.map((subject) => (
        <BookSlider key={subject} title={subjectLabel(subject)} path={`discover/subject/${subject}?page=1`} href={`/discover/subject/${subject}`} />
      ))}
    </div>
  )
}
