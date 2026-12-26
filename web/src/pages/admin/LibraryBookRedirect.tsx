import { Navigate, useParams } from 'react-router'
import useSWR from 'swr'
import type { BookDTO } from '../../api/types'
import { Loadable } from '../../components/admin/Loadable'
import { bookPath } from '../../components/book/util'

/** Queue and history entries only know the library id of a book. */
export function LibraryBookRedirect() {
  const { id = '' } = useParams()
  const { data, error } = useSWR<BookDTO>(`library/${encodeURIComponent(id)}`)
  return (
    <Loadable data={data} error={error}>
      {(book) => <Navigate to={bookPath(book.foreignId)} replace />}
    </Loadable>
  )
}
