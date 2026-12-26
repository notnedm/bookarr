import { useState, type FormEvent } from 'react'
import { api, errorMessage } from '../../api/client'
import { revalidateAll } from '../../api/hooks'
import { providerIds } from '../../api/providerIds'
import { MEDIA_LABELS, MEDIA_TYPES, type BookDTO, type MediaType, type RequestDTO } from '../../api/types'
import { StatusBadge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Checkbox } from '../ui/form'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'
import { CoverImage } from './CoverImage'
import { KindleCheckbox } from './KindleCheckbox'
import { authorNames, isRequestable } from './util'

interface RequestModalProps {
  book: BookDTO
  open: boolean
  onClose: () => void
  /** Media type to preselect; all requestable types when omitted. */
  initial?: MediaType
}

export function RequestModal({ open, onClose, ...props }: RequestModalProps) {
  return (
    <Modal open={open} onClose={onClose} title="Request book">
      {/* Mounted with the dialog, so the selection resets on every open. */}
      <RequestForm {...props} onClose={onClose} />
    </Modal>
  )
}

function RequestForm({ book, initial, onClose }: Omit<RequestModalProps, 'open'>) {
  const requestable = MEDIA_TYPES.filter((type) => isRequestable(book.media[type].status))
  const [selected, setSelected] = useState<MediaType[]>(() => (initial ? requestable.filter((t) => t === initial) : requestable))
  const [submitting, setSubmitting] = useState(false)
  const [kindle, setKindle] = useState(false)
  const ebook = selected.includes('ebook')
  const toast = useToast()

  async function submit(event: FormEvent) {
    event.preventDefault()
    setSubmitting(true)
    try {
      const created = await api.post<RequestDTO[]>('requests', {
        foreignId: book.foreignId,
        providerIds: providerIds(book),
        mediaTypes: selected,
        kindle: kindle && ebook,
      })
      toast.success(
        created.some((r) => r.status === 'pending') ? `Requested "${book.title}"` : `"${book.title}" was approved and is being fetched`,
      )
      onClose()
    } catch (e) {
      toast.error(errorMessage(e))
      setSubmitting(false)
    }
    void revalidateAll()
  }

  return (
    <form onSubmit={submit}>
      <div className="flex gap-4">
        <div className="aspect-[2/3] w-16 shrink-0 overflow-hidden rounded-md">
          <CoverImage src={book.coverUrl} title={book.title} />
        </div>
        <div className="min-w-0">
          <p className="font-semibold text-white">{book.title}</p>
          <p className="text-gray-400">{authorNames(book)}</p>
        </div>
      </div>
      <div className="mt-4 divide-y divide-gray-700 rounded-lg border border-gray-700">
        {MEDIA_TYPES.map((type) => {
          const { status } = book.media[type]
          const disabled = !isRequestable(status)
          return (
            <Checkbox
              key={type}
              className="p-3"
              disabled={disabled}
              checked={selected.includes(type)}
              onChange={(e) => setSelected((list) => (e.target.checked ? [...list, type] : list.filter((t) => t !== type)))}
              label={
                <span className="flex items-center justify-between gap-2">
                  {MEDIA_LABELS[type]}
                  {status !== 'unknown' && <StatusBadge status={status} />}
                </span>
              }
            />
          )
        })}
      </div>
      <KindleCheckbox checked={kindle} onChange={setKindle} disabled={!ebook} />
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="secondary" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" loading={submitting} disabled={selected.length === 0}>
          Request
        </Button>
      </div>
    </form>
  )
}
