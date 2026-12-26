import { MagnifyingGlassIcon } from '@heroicons/react/24/outline'
import { useSearchParams } from 'react-router'
import { useInfiniteBooks, useStatus } from '../api/hooks'
import { BookGrid } from '../components/book/BookGrid'
import { PageHeader } from '../components/layout/PageHeader'
import { EmptyState } from '../components/ui/feedback'
import { Select } from '../components/ui/form'
import { languageName } from '../components/ui/format'

const LANGUAGES = ['en', 'de', 'fr', 'es', 'it', 'pt', 'nl', 'sv', 'no', 'da', 'fi', 'pl', 'ru', 'ja', 'zh']

export function SearchPage() {
  const [params, setParams] = useSearchParams()
  const query = params.get('q')?.trim() ?? ''
  const lang = params.get('lang')
  const { data: status } = useStatus()

  const defaults = status?.languages?.length ? status.languages : ['en']
  const fallback = defaults.join(',')
  const selected = lang ?? fallback
  // The configured default (possibly several languages) and a hand-edited URL stay selectable.
  const options = [...new Set([fallback, ...LANGUAGES, selected])].filter((v) => v !== 'all')

  const { books, loadMore, ...grid } = useInfiniteBooks((i) => {
    if (!query) return null
    const search = new URLSearchParams({ q: query, page: String(i + 1) })
    if (lang) search.set('lang', lang)
    return `search?${search}`
  })

  function setLanguage(value: string) {
    setParams(
      (current) => {
        if (value === fallback) current.delete('lang')
        else current.set('lang', value)
        return current
      },
      { replace: true },
    )
  }

  return (
    <>
      <PageHeader title={query ? `Results for “${query}”` : 'Search'}>
        <Select aria-label="Language" value={selected} onChange={(e) => setLanguage(e.target.value)}>
          <option value="all">All languages</option>
          {options.map((value) => (
            <option key={value} value={value}>
              {value.split(',').map(languageName).join(', ')}
            </option>
          ))}
        </Select>
      </PageHeader>
      {query ? (
        <BookGrid books={books} onLoadMore={loadMore} {...grid} />
      ) : (
        <EmptyState icon={MagnifyingGlassIcon} title="Find your next book" description="Type a title, author or ISBN in the search bar." />
      )}
    </>
  )
}
