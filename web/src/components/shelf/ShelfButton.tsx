import { BookmarkIcon } from '@heroicons/react/24/outline'
import { BookmarkIcon as BookmarkSolidIcon } from '@heroicons/react/24/solid'
import { useState } from 'react'
import { useShelf } from '../../api/shelfHooks'
import type { BookDTO } from '../../api/types'
import { ConfirmDialog } from '../ui/Modal'
import { useToast } from '../ui/Toast'
import { isImported, SHELF_COLORS, SHELF_LABELS } from './util'

/** Bookmark toggle of a book card: adds as "want to read", or removes. */
export function ShelfButton({ book, className = '' }: { book: BookDTO; className?: string }) {
  const { entry, set, remove } = useShelf(book)
  const toast = useToast()
  const [confirming, setConfirming] = useState(false)
  const label = entry ? `Remove ${book.title} from watchlist` : `Add ${book.title} to watchlist`
  const Icon = entry ? BookmarkSolidIcon : BookmarkIcon

  async function toggle() {
    if (!entry) return void set({ status: 'want' })
    // An unmatched import cannot be added again, so there is no Undo.
    if (isImported(book.foreignId)) return setConfirming(true)
    const { status, mediaType, rating, startedAt, finishedAt } = entry
    // Removing loses reading history, so offer to put it back.
    if ((await remove()) && status !== 'want') {
      toast.notify({
        kind: 'success',
        title: 'Removed from watchlist',
        message: book.title,
        action: { label: 'Undo', onClick: () => void set({ status, mediaType, rating, startedAt, finishedAt }) },
      })
    }
  }

  return (
    <>
      <button
        type="button"
        onClick={() => void toggle()}
        aria-label={label}
        title={entry ? `${SHELF_LABELS[entry.status]} · click to remove` : 'Want to read'}
        className={`flex size-7 items-center justify-center rounded-full text-white shadow ring-1 ring-white/30 transition focus-visible:outline-2 focus-visible:outline-indigo-400 ${
          entry ? SHELF_COLORS[entry.status] : 'bg-gray-900/70 hover:bg-gray-900'
        } ${className}`}
      >
        <Icon className="size-4" />
      </button>
      <ConfirmDialog
        open={confirming}
        title="Remove imported book?"
        message={`${book.title} has no match in the book catalogue. To get it back you have to import your file again.`}
        confirmLabel="Remove"
        onClose={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          void remove()
        }}
      />
    </>
  )
}
