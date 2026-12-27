import { ArrowUpTrayIcon, FolderOpenIcon, TrashIcon } from '@heroicons/react/24/outline'
import { useState, type FormEvent } from 'react'
import useSWR from 'swr'
import { api, errorMessage } from '../../../api/client'
import { MEDIA_LABELS, MEDIA_TYPES, type BookDTO, type DeletedFolderDTO, type MediaType, type Page, type UnmappedFolder } from '../../../api/types'
import { Loadable } from '../../../components/admin/Loadable'
import { UploadModal } from '../../../components/admin/UploadFilesModal'
import { useAction } from '../../../components/admin/useAction'
import { CoverImage } from '../../../components/book/CoverImage'
import { authorNames, publishedYear } from '../../../components/book/util'
import { MediaPill } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { EmptyState, Spinner } from '../../../components/ui/feedback'
import { Select, TextInput } from '../../../components/ui/form'
import { formatBytes } from '../../../components/ui/format'
import { ConfirmDialog, Modal } from '../../../components/ui/Modal'

export function ImportPage() {
  const { data, error } = useSWR<UnmappedFolder[]>('library/import/unmapped')
  const [selected, setSelected] = useState<UnmappedFolder>()
  const [deleting, setDeleting] = useState<UnmappedFolder>()
  const [uploading, setUploading] = useState(false)
  const { busy, run } = useAction()

  return (
    <Loadable data={data} error={error}>
      {(folders) => (
        <>
          <div className="mb-3 flex justify-end">
            <Button size="sm" variant="secondary" onClick={() => setUploading(true)}>
              <ArrowUpTrayIcon />
              Upload
            </Button>
          </div>
          {uploading && <UploadBook onClose={() => setUploading(false)} />}
          {folders.length === 0 ? (
            <EmptyState icon={FolderOpenIcon} title="Nothing to import" description="Every folder under your root folders belongs to a book." />
          ) : (
            <ul className="divide-y divide-gray-700 rounded-xl bg-gray-800 ring-1 ring-gray-700">
              {folders.map((folder) => (
                <li key={folder.path} className="flex flex-wrap items-center gap-3 p-4">
                  <div className="min-w-0 flex-1 basis-56">
                    <p className="font-semibold break-words text-white">{folder.name}</p>
                    <p className="font-mono text-xs break-all text-gray-500">{folder.path}</p>
                  </div>
                  <MediaPill type={folder.mediaType} />
                  <span className="text-sm text-gray-400">
                    {folder.files} file{folder.files === 1 ? '' : 's'} · {formatBytes(folder.size)}
                  </span>
                  <Button size="sm" onClick={() => setSelected(folder)}>
                    Match
                  </Button>
                  <Button size="sm" variant="ghost" aria-label={`Delete folder ${folder.name}`} onClick={() => setDeleting(folder)}>
                    <TrashIcon />
                    Delete folder
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <Modal open={!!selected} onClose={() => setSelected(undefined)} title="Import folder" size="lg">
            {selected && <MatchForm folder={selected} onDone={() => setSelected(undefined)} />}
          </Modal>
          <ConfirmDialog
            open={!!deleting}
            title="Delete folder"
            confirmLabel="Delete folder"
            loading={!!busy}
            onClose={() => setDeleting(undefined)}
            onConfirm={async () => {
              if (!deleting) return
              const remove = () => api.del<DeletedFolderDTO>('library/import/unmapped', { path: deleting.path })
              if (await run('delete', remove, 'Folder deleted')) setDeleting(undefined)
            }}
            message={
              deleting && (
                <div className="space-y-2">
                  <p>Permanently delete this folder and everything in it from disk?</p>
                  <p className="font-mono text-xs break-all text-gray-400">{deleting.path}</p>
                  <p>
                    {deleting.files} book file{deleting.files === 1 ? '' : 's'} · {formatBytes(deleting.size)}
                  </p>
                </div>
              )
            }
          />
        </>
      )}
    </Loadable>
  )
}

function UploadBook({ onClose }: { onClose: () => void }) {
  const [picked, setPicked] = useState<BookDTO>()
  const [mediaType, setMediaType] = useState<MediaType>('ebook')
  const target = picked && {
    foreignId: picked.foreignId,
    // Pins the record on screen, so the server cannot resolve to another edition.
    providerIds: { openLibraryId: picked.openLibraryId, hardcoverId: picked.hardcoverId, googleId: picked.googleId, asin: picked.audiobook?.asin },
  }

  return (
    <UploadModal open onClose={onClose} mediaType={mediaType} target={target}>
      <BookPicker initialQuery="" picked={picked?.foreignId} onPick={setPicked} />
      <MediaTypeSelect value={mediaType} onChange={setMediaType} />
    </UploadModal>
  )
}

function MediaTypeSelect({ value, onChange, className }: { value: MediaType; onChange: (type: MediaType) => void; className?: string }) {
  return (
    <Select aria-label="Media type" value={value} onChange={(e) => onChange(e.target.value as MediaType)} className={className}>
      {MEDIA_TYPES.map((type) => (
        <option key={type} value={type}>
          {MEDIA_LABELS[type]}
        </option>
      ))}
    </Select>
  )
}

function BookPicker({ initialQuery, picked, onPick }: { initialQuery: string; picked: string | undefined; onPick: (book: BookDTO | undefined) => void }) {
  const [text, setText] = useState(initialQuery)
  const [query, setQuery] = useState(initialQuery)
  const { data, error, isLoading } = useSWR<Page<BookDTO>>(query ? `search?${new URLSearchParams({ q: query, lang: 'all' })}` : null)

  function search(event: FormEvent) {
    event.preventDefault()
    onPick(undefined)
    setQuery(text.trim())
  }

  return (
    <>
      <form onSubmit={search} className="flex gap-2">
        <TextInput aria-label="Search books" value={text} onChange={(e) => setText(e.target.value)} />
        <Button type="submit" variant="secondary">
          Search
        </Button>
      </form>
      <div className="h-72 overflow-y-auto rounded-lg border border-gray-700">
        {isLoading ? (
          <div className="flex justify-center p-8">
            <Spinner />
          </div>
        ) : error ? (
          <p className="p-4 text-red-300">{errorMessage(error)}</p>
        ) : !data?.results.length ? (
          <p className="p-4 text-gray-400">{query ? 'No matches. Try a different title.' : 'Search for the book these files belong to.'}</p>
        ) : (
          <ul className="divide-y divide-gray-700">
            {data.results.map((book) => (
              <li key={book.foreignId}>
                <button
                  type="button"
                  aria-pressed={picked === book.foreignId}
                  onClick={() => onPick(book)}
                  className={`flex w-full items-center gap-3 p-2 text-left ${picked === book.foreignId ? 'bg-indigo-600/40' : 'hover:bg-gray-700'}`}
                >
                  <span className="block aspect-[2/3] w-10 shrink-0 overflow-hidden rounded">
                    <CoverImage src={book.coverUrl} title={book.title} />
                  </span>
                  <span className="min-w-0">
                    <span className="block truncate font-medium text-white">{book.title}</span>
                    <span className="block truncate text-xs text-gray-400">
                      {[authorNames(book), publishedYear(book)].filter(Boolean).join(' · ')}
                    </span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </>
  )
}

function MatchForm({ folder, onDone }: { folder: UnmappedFolder; onDone: () => void }) {
  const [picked, setPicked] = useState<string>()
  const [mediaType, setMediaType] = useState<MediaType>(folder.mediaType)
  const { busy, run } = useAction()

  async function submit() {
    if (await run('import', () => api.post('library/import', { path: folder.path, foreignId: picked, mediaType }), 'Folder imported')) onDone()
  }

  return (
    <div className="space-y-4">
      <p className="font-mono text-xs break-all text-gray-500">{folder.path}</p>
      <BookPicker initialQuery={`${folder.guessTitle} ${folder.guessAuthor}`.trim() || folder.name} picked={picked} onPick={(book) => setPicked(book?.foreignId)} />
      <div className="flex flex-wrap items-center justify-end gap-2">
        <MediaTypeSelect value={mediaType} onChange={setMediaType} className="mr-auto" />
        <Button variant="secondary" onClick={onDone}>
          Cancel
        </Button>
        <Button disabled={!picked} loading={!!busy} onClick={() => void submit()}>
          Import
        </Button>
      </div>
    </div>
  )
}
