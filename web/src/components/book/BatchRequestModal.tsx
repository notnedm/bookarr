import { useState, type FormEvent } from 'react'
import { api, errorMessage } from '../../api/client'
import { revalidateAll } from '../../api/hooks'
import { MEDIA_LABELS, MEDIA_TYPES, type BookDTO, type MediaType, type RequestDTO } from '../../api/types'
import { StatusBadge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Checkbox } from '../ui/form'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'
import { KindleCheckbox } from './KindleCheckbox'
import { isRequestable } from './util'

export interface BatchItem {
  foreignId: string
  title: string
  position?: string
  /** Unknown (treated as requestable) when the book's state couldn't be loaded. */
  media?: BookDTO['media']
}

interface BatchRequestModalProps {
  title: string
  items: BatchItem[]
  open: boolean
  onClose: () => void
}

/** Requests several books at once: a whole series, or the parts of a collection. */
export function BatchRequestModal({ title, open, onClose, items }: BatchRequestModalProps) {
  return (
    <Modal open={open} onClose={onClose} title={title}>
      {/* Mounted with the dialog, so the selection resets on every open. */}
      <BatchForm items={items} onClose={onClose} />
    </Modal>
  )
}

const canRequest = (item: BatchItem, type: MediaType) => !item.media || isRequestable(item.media[type].status)

function BatchForm({ items, onClose }: Pick<BatchRequestModalProps, 'items' | 'onClose'>) {
  const [selected, setSelected] = useState<MediaType[]>(['ebook'])
  const [kindle, setKindle] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const toast = useToast()

  const ebook = selected.includes('ebook')
  const foreignIds = items.filter((item) => selected.some((type) => canRequest(item, type))).map((item) => item.foreignId)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setSubmitting(true)
    try {
      const created = await api.post<RequestDTO[]>('requests/batch', { foreignIds, mediaTypes: selected, kindle: kindle && ebook })
      toast.success(created.length === 1 ? '1 request created' : `${created.length} requests created`)
      onClose()
    } catch (e) {
      toast.error(errorMessage(e))
      setSubmitting(false)
    }
    void revalidateAll()
  }

  return (
    <form onSubmit={submit}>
      <div className="flex gap-6">
        {MEDIA_TYPES.map((type) => (
          <Checkbox
            key={type}
            label={MEDIA_LABELS[type]}
            checked={selected.includes(type)}
            onChange={(e) => setSelected((list) => (e.target.checked ? [...list, type] : list.filter((t) => t !== type)))}
          />
        ))}
      </div>
      <KindleCheckbox checked={kindle} onChange={setKindle} disabled={!ebook} />
      <ul className="mt-4 max-h-72 divide-y divide-gray-700 overflow-y-auto rounded-lg border border-gray-700">
        {items.map((item) => (
          <li key={item.foreignId} className="px-3 py-2">
            <p className="font-medium text-gray-100">
              {item.position && <span className="mr-1 text-indigo-400">#{item.position}</span>}
              {item.title}
            </p>
            <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-400">
              {selected.map((type) => (
                <span key={type} className="flex items-center gap-1">
                  {MEDIA_LABELS[type]}:
                  {canRequest(item, type) ? <span className="text-indigo-300">will be requested</span> : <StatusBadge status={item.media![type].status} />}
                </span>
              ))}
            </div>
          </li>
        ))}
      </ul>
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="secondary" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" loading={submitting} disabled={foreignIds.length === 0}>
          {foreignIds.length === 1 ? 'Request 1 book' : `Request ${foreignIds.length} books`}
        </Button>
      </div>
    </form>
  )
}
