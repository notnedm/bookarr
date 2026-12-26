import { BookmarkIcon, CheckIcon, ChevronDownIcon, TrashIcon } from '@heroicons/react/24/outline'
import { BookmarkIcon as BookmarkSolidIcon } from '@heroicons/react/24/solid'
import { useShelf } from '../../api/shelfHooks'
import { MEDIA_LABELS, MEDIA_TYPES, type BookDTO } from '../../api/types'
import { Button, buttonClasses } from '../ui/Button'
import { Dropdown } from '../ui/Dropdown'
import { TextInput } from '../ui/form'
import { useToast } from '../ui/Toast'
import { StarRating } from './StarRating'
import { dateInputValue, dateToTimestamp, SHELF_LABELS, SHELF_STATUSES } from './util'

/** "Want to read", or the status dropdown once the book is on the shelf. */
export function ShelfMenu({ book }: { book: BookDTO }) {
  const { entry, set, remove } = useShelf(book)

  if (!entry) {
    return (
      <Button size="lg" variant="secondary" onClick={() => void set({ status: 'want' })}>
        <BookmarkIcon />
        Want to read
      </Button>
    )
  }

  return (
    <Dropdown
      triggerLabel={`Reading status: ${SHELF_LABELS[entry.status]}`}
      triggerClassName={buttonClasses('secondary', 'lg')}
      trigger={
        <>
          <BookmarkSolidIcon />
          {SHELF_LABELS[entry.status]}
          <ChevronDownIcon />
        </>
      }
      items={[
        ...SHELF_STATUSES.map((status) => ({
          label: SHELF_LABELS[status],
          icon: status === entry.status ? CheckIcon : BookmarkIcon,
          onClick: () => {
            if (status !== entry.status) void set({ status })
          },
        })),
        { label: 'Remove', icon: TrashIcon, danger: true, onClick: () => void remove() },
      ]}
    />
  )
}

/** How, when and how well a book was read; shown once reading has started. */
export function ShelfDetails({ book }: { book: BookDTO }) {
  const { entry, set } = useShelf(book)
  const toast = useToast()
  if (!entry || entry.status === 'want') return null

  const { status, mediaType } = entry
  const finished = status === 'finished'
  const started = entry.startedAt ? dateInputValue(entry.startedAt) : ''
  const ended = entry.finishedAt ? dateInputValue(entry.finishedAt) : ''
  const today = dateInputValue(new Date())

  function dateField(field: 'startedAt' | 'finishedAt', label: string, value: string, max: string) {
    // Uncontrolled and committed on blur: typing a date passes through partial years.
    function commit(input: HTMLInputElement) {
      const next = input.value
      if (next === value) return
      if (next >= '1900-01-01' && next <= max) return void set({ status, [field]: dateToTimestamp(next) })
      if (next) toast.error(field === 'startedAt' && next > max ? `Pick a start date up to ${max}` : 'Pick a date in the past')
      input.value = value
    }
    return (
      <label className="flex flex-col gap-1.5 text-sm font-medium text-gray-300">
        {label}
        <TextInput
          key={value}
          type="date"
          defaultValue={value}
          min="1900-01-01"
          max={max}
          onBlur={(e) => commit(e.currentTarget)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') commit(e.currentTarget)
          }}
        />
      </label>
    )
  }

  return (
    <section aria-label="Your reading" className="mt-8 flex flex-wrap items-end gap-x-8 gap-y-4 rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
      <div className="flex flex-col gap-1.5">
        <span className="text-sm font-medium text-gray-300">How did you read it?</span>
        <div role="group" aria-label="How did you read it?" className="flex rounded-md bg-gray-900 p-0.5 ring-1 ring-gray-700">
          {MEDIA_TYPES.map((type) => (
            <button
              key={type}
              type="button"
              aria-pressed={mediaType === type}
              onClick={() => void set({ status, mediaType: type })}
              className={`rounded px-3 py-1.5 text-sm font-medium ${mediaType === type ? 'bg-indigo-600 text-white' : 'text-gray-300 hover:text-white'}`}
            >
              {MEDIA_LABELS[type]}
            </button>
          ))}
        </div>
      </div>
      {finished && (
        <div className="flex flex-col gap-1.5">
          <span className="text-sm font-medium text-gray-300">Your rating</span>
          <StarRating value={entry.rating} onChange={(rating) => void set({ status, rating })} className="size-7" />
        </div>
      )}
      {dateField('startedAt', 'Started', started, ended || today)}
      {finished && dateField('finishedAt', 'Finished', ended, today)}
    </section>
  )
}
