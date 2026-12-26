import { useState, type FormEvent } from 'react'
import { setSeriesExclusions } from '../../api/bookHooks'
import { api, errorMessage } from '../../api/client'
import { revalidateAll } from '../../api/hooks'
import { MEDIA_LABELS, MEDIA_TYPES, Permission, type BookDTO, type MediaType, type ProviderIDs, type RequestDTO } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { StatusBadge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Checkbox } from '../ui/form'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'
import { KindleCheckbox } from './KindleCheckbox'
import { isRequestable } from './util'

export interface BatchItem {
  foreignId: string
  /** Of the listed record, when the listing carries them. */
  providerIds?: ProviderIDs
  title: string
  position?: string
  /** Unknown (treated as requestable) when the book's state couldn't be loaded. */
  media?: BookDTO['media']
  /** Left out of the series; unchecked by default. */
  excluded?: boolean
}

interface BatchRequestModalProps {
  title: string
  items: BatchItem[]
  /**
   * Set when requesting a series: only its numbered books start checked, and
   * managers can save the unchecked ones as exclusions.
   */
  seriesForeignId?: string
  open: boolean
  onClose: () => void
}

/** Requests several books at once: a whole series, or the parts of a collection. */
export function BatchRequestModal({ title, open, onClose, items, seriesForeignId }: BatchRequestModalProps) {
  return (
    <Modal open={open} onClose={onClose} title={title}>
      {/* Mounted with the dialog, so the selection resets on every open. */}
      <BatchForm items={items} seriesForeignId={seriesForeignId} onClose={onClose} />
    </Modal>
  )
}

const canRequest = (item: BatchItem, type: MediaType) => !item.media || isRequestable(item.media[type].status)

/** A main entry of a series: a whole number from 1, unlike novellas and prequels. */
const isNumbered = (position?: string) => Number.isInteger(Number(position)) && Number(position) >= 1

function BatchForm({ items, seriesForeignId, onClose }: Pick<BatchRequestModalProps, 'items' | 'seriesForeignId' | 'onClose'>) {
  const [selected, setSelected] = useState<MediaType[]>(['ebook'])
  const [kindle, setKindle] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const toast = useToast()
  const { can } = useAuth()
  const [remember, setRemember] = useState(true)
  /** The user's choices; other books follow the default. */
  const [picked, setPicked] = useState<Record<string, boolean>>({})

  const ebook = selected.includes('ebook')
  const requestable = (item: BatchItem) => selected.some((type) => canRequest(item, type))
  const checked = (item: BatchItem) =>
    requestable(item) && (picked[item.foreignId] ?? (!seriesForeignId || (!item.excluded && isNumbered(item.position))))
  const chosen = items.filter(checked)
  const foreignIds = chosen.map((item) => item.foreignId)
  const rememberable = seriesForeignId && can(Permission.ManageLibrary) ? seriesForeignId : undefined

  /** Saves what was left unchecked as exclusions, and takes back checked ones. */
  async function saveExclusions(seriesId: string) {
    const open = items.filter(requestable)
    const exclude = open.filter((item) => !checked(item) && !item.excluded).map((item) => item.foreignId)
    const include = open.filter((item) => checked(item) && item.excluded).map((item) => item.foreignId)
    if (exclude.length) await setSeriesExclusions(seriesId, exclude, true)
    if (include.length) await setSeriesExclusions(seriesId, include, false)
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    setSubmitting(true)
    try {
      if (rememberable && remember) await saveExclusions(rememberable)
      const created = await api.post<RequestDTO[]>('requests/batch', {
        foreignIds,
        providerIds: Object.fromEntries(chosen.map((item) => [item.foreignId, item.providerIds])),
        mediaTypes: selected,
        kindle: kindle && ebook,
      })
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
          <li key={item.foreignId}>
            <label className={`flex items-start gap-3 px-3 py-2 ${requestable(item) ? 'cursor-pointer' : 'opacity-60'}`}>
              <input
                type="checkbox"
                className="mt-0.5 size-4 shrink-0 accent-indigo-500"
                disabled={!requestable(item)}
                checked={checked(item)}
                onChange={(e) => setPicked((choices) => ({ ...choices, [item.foreignId]: e.target.checked }))}
              />
              <span className="min-w-0 flex-1">
                <span className="block font-medium text-gray-100">
                  {item.position && <span className="mr-1 text-indigo-400">#{item.position}</span>}
                  {item.title}
                </span>
                <span className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-400">
                  {item.excluded && <span>Excluded from the series</span>}
                  {selected.map((type) => (
                    <span key={type} className="flex items-center gap-1">
                      {MEDIA_LABELS[type]}:
                      {!canRequest(item, type) ? (
                        <StatusBadge status={item.media![type].status} />
                      ) : checked(item) ? (
                        <span className="text-indigo-300">will be requested</span>
                      ) : (
                        <span>not requested</span>
                      )}
                    </span>
                  ))}
                </span>
              </span>
            </label>
          </li>
        ))}
      </ul>
      {rememberable && (
        <Checkbox
          className="mt-4"
          label="Remember exclusions for this series"
          description="Unchecked books are skipped by series searches and left out of the progress count"
          checked={remember}
          onChange={(e) => setRemember(e.target.checked)}
        />
      )}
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
