import { BookOpenIcon } from '@heroicons/react/24/outline'
import { Link, useSearchParams } from 'react-router'
import { useInfiniteBooks } from '../api/hooks'
import { Permission } from '../api/types'
import { useAuth } from '../auth/AuthProvider'
import { BookGrid } from '../components/book/BookGrid'
import { PageHeader } from '../components/layout/PageHeader'
import { buttonClasses } from '../components/ui/Button'
import { EmptyState } from '../components/ui/feedback'
import { Select } from '../components/ui/form'

const PAGE_SIZE = 40

const TYPE_CHIPS = [
  ['', 'All'],
  ['ebook', 'Ebooks'],
  ['audiobook', 'Audiobooks'],
]

export function LibraryPage() {
  const { can } = useAuth()
  const [params, setParams] = useSearchParams()
  const manager = can(Permission.ManageLibrary)
  const mediaType = params.get('mediaType') ?? ''
  const status = manager ? (params.get('status') ?? 'all') : 'available'
  const sort = params.get('sort') ?? 'title'

  const { books, loadMore, ...grid } = useInfiniteBooks((i) => {
    const query = new URLSearchParams({ status, sort, take: String(PAGE_SIZE), skip: String(i * PAGE_SIZE) })
    if (mediaType) query.set('mediaType', mediaType)
    return `library?${query}`
  })

  function set(key: string, value: string) {
    setParams(
      (current) => {
        if (value) current.set(key, value)
        else current.delete(key)
        return current
      },
      { replace: true },
    )
  }

  return (
    <>
      <PageHeader title="Library">
        {manager && (
          <Select aria-label="Status" value={status} onChange={(e) => set('status', e.target.value)}>
            <option value="all">All statuses</option>
            <option value="available">Available</option>
            <option value="missing">Missing</option>
            <option value="downloading">Downloading</option>
          </Select>
        )}
        <Select aria-label="Sort by" value={sort} onChange={(e) => set('sort', e.target.value)}>
          <option value="title">Title</option>
          <option value="added">Recently added</option>
          <option value="author">Author</option>
        </Select>
      </PageHeader>
      <div className="mb-4 flex gap-2">
        {TYPE_CHIPS.map(([value, label]) => (
          <button
            key={label}
            type="button"
            aria-pressed={mediaType === value}
            onClick={() => set('mediaType', value)}
            className={`rounded-full px-4 py-1.5 text-sm font-medium transition ${
              mediaType === value ? 'bg-gradient-to-br from-indigo-600 to-purple-600 text-white' : 'bg-gray-800 text-gray-300 ring-1 ring-gray-700 hover:bg-gray-700'
            }`}
          >
            {label}
          </button>
        ))}
      </div>
      <BookGrid
        books={books}
        onLoadMore={loadMore}
        {...grid}
        empty={
          <EmptyState
            icon={BookOpenIcon}
            title="No books here yet"
            description="Books appear in the library once they're added or a request is fulfilled."
            action={
              <Link to="/" className={buttonClasses()}>
                Discover books
              </Link>
            }
          />
        }
      />
    </>
  )
}
