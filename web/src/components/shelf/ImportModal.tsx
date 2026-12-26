import { ArrowUpTrayIcon } from '@heroicons/react/24/outline'
import { useEffect, useRef, useState } from 'react'
import { errorMessage } from '../../api/client'
import { revalidateShelf, startShelfImport, useLatestImport, type ShelfImport } from '../../api/shelfHooks'
import { Button } from '../ui/Button'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'

const SOURCES = [
  { name: 'Goodreads', href: 'https://www.goodreads.com/review/import', steps: 'Open the page, click “Export Library” and download the CSV.' },
  { name: 'StoryGraph', href: 'https://app.thestorygraph.com/user-export', steps: 'Open the page, generate the export and download the CSV.' },
]

const SOURCE_NAMES = { goodreads: 'Goodreads', storygraph: 'StoryGraph' }

/** Imports a Goodreads or StoryGraph CSV export; keep it mounted to follow a running import. */
export function ImportModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const toast = useToast()
  const latest = useLatestImport().data
  const [uploading, setUploading] = useState(false)
  const [dragging, setDragging] = useState(false)
  // A finished import the user has moved on from.
  const [dismissed, setDismissed] = useState<string>()
  const running = latest?.status === 'running'
  const shown = latest && latest.importId !== dismissed ? latest : undefined

  const wasRunning = useRef(false)
  useEffect(() => {
    if (wasRunning.current && !running) void revalidateShelf()
    wasRunning.current = running
  }, [running])

  async function upload(file: File | undefined) {
    if (!file || uploading) return
    setUploading(true)
    try {
      await startShelfImport(file)
      setDismissed(undefined)
    } catch (error) {
      toast.error(errorMessage(error))
    } finally {
      setUploading(false)
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Import your reading history"
      size="lg"
      footer={
        <>
          {shown && !running && (
            <Button variant="secondary" onClick={() => setDismissed(shown.importId)}>
              Import another file
            </Button>
          )}
          <Button onClick={onClose}>{running ? 'Continue in background' : 'Close'}</Button>
        </>
      }
    >
      {shown ? (
        <Progress result={shown} />
      ) : (
        <div className="space-y-4">
          <ul className="space-y-2">
            {SOURCES.map(({ name, href, steps }) => (
              <li key={name}>
                <a href={href} target="_blank" rel="noreferrer" className="font-semibold text-indigo-400 hover:underline">
                  Export from {name}
                </a>
                <span className="block text-gray-400">{steps}</span>
              </li>
            ))}
          </ul>
          <label
            onDragOver={(e) => {
              e.preventDefault()
              setDragging(true)
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={(e) => {
              e.preventDefault()
              setDragging(false)
              void upload(e.dataTransfer.files[0])
            }}
            className={`flex cursor-pointer flex-col items-center gap-2 rounded-lg border-2 border-dashed p-8 text-center transition focus-within:border-indigo-400 hover:border-indigo-400 ${
              dragging ? 'border-indigo-400 bg-indigo-500/10' : 'border-gray-600'
            }`}
          >
            <ArrowUpTrayIcon className="size-8 text-gray-400" />
            <span className="font-semibold text-white">{uploading ? 'Uploading…' : 'Drop the CSV file here or click to choose it'}</span>
            <span className="text-gray-400">Up to 10 MB</span>
            <input
              type="file"
              accept=".csv,text/csv"
              className="sr-only"
              disabled={uploading}
              onChange={(e) => {
                void upload(e.target.files?.[0])
                e.target.value = ''
              }}
            />
          </label>
        </div>
      )}
    </Modal>
  )
}

function Progress({ result }: { result: ShelfImport }) {
  const { status, done, total, unmatchedRows } = result
  const source = SOURCE_NAMES[result.source]
  const counts: [string, number][] = [
    ['Added', result.added],
    ['Updated', result.updated],
    ['Not matched', result.unmatched],
    ['Skipped', result.skipped],
  ]

  return (
    <div className="space-y-4">
      <p role="status">
        {status === 'running' ? `Importing from ${source}… ${done} of ${total} books` : status === 'failed' ? result.error : `Imported ${total} books from ${source}.`}
      </p>
      {status === 'running' && (
        <>
          <div role="progressbar" aria-valuenow={done} aria-valuemax={total} className="h-2 overflow-hidden rounded-full bg-gray-700">
            <div className="h-full rounded-full bg-gradient-to-r from-indigo-500 to-purple-500 transition-all" style={{ width: `${(done / (total || 1)) * 100}%` }} />
          </div>
          <p className="text-gray-400">Books are looked up one by one, so a large library takes a while. You can close this window.</p>
        </>
      )}
      <dl className="grid grid-cols-4 gap-2 text-center">
        {counts.map(([label, value]) => (
          <div key={label} className="flex flex-col-reverse rounded-lg bg-gray-700/50 p-2">
            <dt className="text-xs text-gray-400">{label}</dt>
            <dd className="text-2xl font-bold text-white">{value}</dd>
          </div>
        ))}
      </dl>
      {status !== 'running' && unmatchedRows.length > 0 && (
        <div>
          <p className="mb-2">No match found for these. They are on your shelf anyway and count in Unbound:</p>
          <ul className="max-h-48 divide-y divide-gray-700 overflow-y-auto rounded-lg bg-gray-900/50 px-3">
            {unmatchedRows.map((row, i) => (
              <li key={i} className="py-1.5">
                <span className="text-white">{row.title}</span>
                <span className="text-gray-400"> · {[row.author, row.isbn].filter(Boolean).join(' · ')}</span>
              </li>
            ))}
          </ul>
          {result.unmatched > unmatchedRows.length && <p className="mt-2 text-gray-400">and {result.unmatched - unmatchedRows.length} more.</p>}
        </div>
      )}
    </div>
  )
}
