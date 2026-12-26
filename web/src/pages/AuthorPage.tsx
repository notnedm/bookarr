import { ExclamationTriangleIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { useParams } from 'react-router'
import { errorMessage } from '../api/client'
import { useAuthor } from '../api/hooks'
import { BookGrid } from '../components/book/BookGrid'
import { EmptyState, Skeleton } from '../components/ui/feedback'
import { imageSrc } from '../lib/imageSrc'

export function AuthorPage() {
  const { foreignId = '' } = useParams()
  const { data: author, error, isLoading } = useAuthor(foreignId)
  const [expanded, setExpanded] = useState(false)

  if (!author) {
    if (error) return <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load this author" description={errorMessage(error)} />
    return (
      <>
        <Skeleton className="mb-8 h-40 rounded-xl" />
        <BookGrid books={[]} isLoading={isLoading} />
      </>
    )
  }

  const lifespan = author.birthDate || author.deathDate ? `${author.birthDate ?? '?'} – ${author.deathDate ?? ''}` : null

  return (
    <>
      <header className="mb-8 flex flex-col gap-6 sm:flex-row">
        {author.imageUrl && <img src={imageSrc(author.imageUrl)} alt="" className="size-40 shrink-0 rounded-full object-cover ring-1 ring-gray-700" />}
        <div className="min-w-0">
          <h1 className="text-3xl font-bold text-white sm:text-4xl">{author.name}</h1>
          {lifespan && <p className="mt-1 text-sm text-gray-400">{lifespan}</p>}
          {author.bio && (
            <>
              <p className={`mt-3 max-w-3xl whitespace-pre-line text-gray-300 ${expanded ? '' : 'line-clamp-4'}`}>{author.bio}</p>
              {author.bio.length > 300 && (
                <button type="button" onClick={() => setExpanded(!expanded)} className="mt-1 text-sm text-indigo-400 hover:underline">
                  {expanded ? 'Show less' : 'Read more'}
                </button>
              )}
            </>
          )}
        </div>
      </header>
      <h2 className="mb-4 text-xl font-bold text-white">Books</h2>
      <BookGrid books={author.works ?? []} isLoading={false} />
    </>
  )
}
