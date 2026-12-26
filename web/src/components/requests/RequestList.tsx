import { ArrowPathIcon, CheckIcon, InboxStackIcon, TrashIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { api, errorMessage } from '../../api/client'
import { revalidateAll, useRequests } from '../../api/hooks'
import { Permission, type RequestDTO } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { imageSrc } from '../../lib/imageSrc'
import { CoverImage } from '../book/CoverImage'
import { authorNames, bookPath, publishedYear } from '../book/util'
import { Avatar } from '../layout/Avatar'
import { Badge, MediaPill, StatusBadge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { EmptyState, Skeleton } from '../ui/feedback'
import { TextInput } from '../ui/form'
import { formatRelativeTime } from '../ui/format'
import { ConfirmDialog, Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'

const PAGE_SIZE = 10

interface RequestListProps {
  filter: string
  mine?: boolean
  page: number
  onPageChange: (page: number) => void
  /** Replaces the default text of the empty state. */
  emptyDescription?: string
}

/** The most the API returns at once; beyond it the needs-action filter pages. */
const NEEDS_ACTION_LIMIT = 100

/** Every request: those waiting for a manager first, then the rest, newest first. */
export function PrioritisedRequestList({ page, onPageChange }: Pick<RequestListProps, 'page' | 'onPageChange'>) {
  const { data, error } = useRequests({ filter: 'needs-action', take: NEEDS_ACTION_LIMIT })
  const waiting = !!data?.total

  return (
    <div className="space-y-8">
      {!data && error && <EmptyState title="Couldn't load the requests needing action" description={errorMessage(error)} />}
      {waiting && (
        <section>
          <h2 className="mb-3 flex items-center gap-2 text-lg font-bold text-white">
            Needs action <Badge color="yellow">{data.total}</Badge>
          </h2>
          <RequestCards requests={data.results} />
          {data.total > data.results.length && (
            <Link to="?filter=needs-action" className="mt-3 inline-block text-sm text-indigo-400 hover:underline">
              Show all {data.total}
            </Link>
          )}
        </section>
      )}
      <section>
        {waiting && <h2 className="mb-3 text-lg font-bold text-white">Everything else</h2>}
        <RequestList filter="other" page={page} onPageChange={onPageChange} emptyDescription={waiting ? 'Nothing else has been requested.' : 'Requested books show up here.'} />
      </section>
    </div>
  )
}

function RequestCards({ requests }: { requests: RequestDTO[] }) {
  return (
    <ul className="space-y-4">
      {requests.map((request) => (
        <RequestCard key={request.id} request={request} />
      ))}
    </ul>
  )
}

export function RequestList({ filter, mine, page, onPageChange, emptyDescription }: RequestListProps) {
  const { data, error, isLoading } = useRequests({ filter, mine, take: PAGE_SIZE, skip: (page - 1) * PAGE_SIZE })

  if (isLoading) {
    return (
      <div className="space-y-4">
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} className="h-36 rounded-xl" />
        ))}
      </div>
    )
  }
  if (!data) return <EmptyState title="Couldn't load requests" description={error && errorMessage(error)} />

  const pages = Math.max(1, Math.ceil(data.total / PAGE_SIZE))
  return (
    <>
      {data.results.length === 0 ? (
        <EmptyState icon={InboxStackIcon} title="No requests" description={emptyDescription ?? (filter === 'all' ? 'Requested books show up here.' : 'No requests match this filter.')} />
      ) : (
        <RequestCards requests={data.results} />
      )}
      {(pages > 1 || page > 1) && (
        <div className="mt-6 flex items-center justify-between gap-3 text-sm text-gray-400">
          <Button variant="secondary" disabled={page <= 1} onClick={() => onPageChange(Math.min(page - 1, pages))}>
            Previous
          </Button>
          <span>
            Page {page} of {pages}
          </span>
          <Button variant="secondary" disabled={page >= pages} onClick={() => onPageChange(page + 1)}>
            Next
          </Button>
        </div>
      )}
    </>
  )
}

type Action = 'approve' | 'decline' | 'retry' | 'delete'

function RequestCard({ request }: { request: RequestDTO }) {
  const { user, can } = useAuth()
  const toast = useToast()
  const [busy, setBusy] = useState<Action>()
  const [dialog, setDialog] = useState<'decline' | 'delete'>()
  const [reason, setReason] = useState('')

  const { book, status, mediaType, requestedBy, modifiedBy } = request
  const manager = can(Permission.ManageRequests)
  const canDelete = manager || (requestedBy.id === user.id && status === 'pending')

  async function run(action: Action, call: () => Promise<unknown>, done: string) {
    setBusy(action)
    try {
      await call()
      toast.success(done)
      setDialog(undefined)
    } catch (e) {
      toast.error(errorMessage(e))
    }
    await revalidateAll()
    setBusy(undefined)
  }

  function decline(event: FormEvent) {
    event.preventDefault()
    void run('decline', () => api.post(`requests/${request.id}/decline`, { reason: reason.trim() || undefined }), 'Request declined')
  }

  return (
    <li className="relative overflow-hidden rounded-xl bg-gray-800 ring-1 ring-gray-700">
      {book.coverUrl && <img src={imageSrc(book.coverUrl)} alt="" loading="lazy" className="absolute inset-0 size-full object-cover opacity-10 blur-sm" />}
      <div className="relative flex flex-wrap gap-4 p-4 sm:flex-nowrap">
        <Link to={bookPath(book.foreignId)} className="aspect-[2/3] w-20 shrink-0 self-start overflow-hidden rounded-md shadow-lg">
          <CoverImage src={book.coverUrl} title={book.title} />
        </Link>
        <div className="min-w-0 flex-1">
          <p className="text-xs text-gray-400">{publishedYear(book)}</p>
          <Link to={bookPath(book.foreignId)} className="line-clamp-2 text-lg font-bold text-white hover:underline">
            {book.title}
          </Link>
          <p className="truncate text-sm text-gray-400">{authorNames(book)}</p>
          <div className="mt-2 flex items-center gap-2">
            <MediaPill type={mediaType} />
            <StatusBadge status={status} />
            {request.kindle && <Badge color="amber">Kindle</Badge>}
          </div>
          {request.note && <p className="mt-2 text-sm break-words text-gray-400">{request.note}</p>}
        </div>
        <div className="w-full space-y-2 text-sm text-gray-400 sm:w-52">
          <div className="flex items-center gap-2">
            <Avatar user={requestedBy} className="size-6" />
            <span className="truncate">
              <span className="text-gray-200">{requestedBy.username}</span> · {formatRelativeTime(request.createdAt)}
            </span>
          </div>
          {modifiedBy && (
            <p className="truncate text-xs">
              Updated by {modifiedBy.username} {formatRelativeTime(request.updatedAt)}
            </p>
          )}
        </div>
        <div className="flex w-full flex-wrap items-center justify-end gap-2 sm:w-32 sm:flex-col sm:items-stretch sm:justify-center">
          {manager && status === 'pending' && (
            <>
              <Button variant="success" size="sm" loading={busy === 'approve'} disabled={!!busy} onClick={() => void run('approve', () => api.post(`requests/${request.id}/approve`), 'Request approved')}>
                <CheckIcon />
                Approve
              </Button>
              <Button variant="danger" size="sm" disabled={!!busy} onClick={() => setDialog('decline')}>
                <XMarkIcon />
                Decline
              </Button>
            </>
          )}
          {manager && (status === 'failed' || status === 'approved') && (
            <Button size="sm" loading={busy === 'retry'} disabled={!!busy} onClick={() => void run('retry', () => api.post(`requests/${request.id}/retry`), 'Searching again')}>
              <ArrowPathIcon />
              Retry
            </Button>
          )}
          {canDelete && (
            <Button variant="secondary" size="sm" disabled={!!busy} onClick={() => setDialog('delete')}>
              <TrashIcon />
              Delete
            </Button>
          )}
        </div>
      </div>

      <Modal open={dialog === 'decline'} onClose={() => setDialog(undefined)} title="Decline request">
        <form onSubmit={decline}>
          <label className="block">
            <span className="mb-1 block">Reason (optional)</span>
            <TextInput value={reason} onChange={(e) => setReason(e.target.value)} maxLength={500} />
          </label>
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setDialog(undefined)}>
              Cancel
            </Button>
            <Button type="submit" variant="danger" loading={busy === 'decline'}>
              Decline
            </Button>
          </div>
        </form>
      </Modal>
      <ConfirmDialog
        open={dialog === 'delete'}
        title="Delete request"
        message={`Delete the request for "${book.title}"?`}
        confirmLabel="Delete"
        loading={busy === 'delete'}
        onClose={() => setDialog(undefined)}
        onConfirm={() => void run('delete', () => api.del(`requests/${request.id}`), 'Request deleted')}
      />
    </li>
  )
}
