import type { PackBook } from '../../api/types'
import { Badge } from '../ui/Badge'

/** Chips naming the books a pack covers. */
export function PackBooks({ books }: { books: PackBook[] }) {
  return (
    <>
      {books.map((book) => (
        <Badge key={book.mediaId} className="max-w-full">
          <span className="truncate">
            {book.position && `#${book.position} `}
            {book.title}
          </span>
        </Badge>
      ))}
    </>
  )
}
