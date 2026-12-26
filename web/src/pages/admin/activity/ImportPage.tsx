import { FolderOpenIcon } from '@heroicons/react/24/outline'
import { useState, type FormEvent } from 'react'
import useSWR from 'swr'
import { api, errorMessage } from '../../../api/client'
import { MEDIA_LABELS, MEDIA_TYPES, type BookDTO, type MediaType, type Page, type UnmappedFolder } from '../../../api/types'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { CoverImage } from '../../../components/book/CoverImage'
import { authorNames, publishedYear } from '../../../components/book/util'
import { MediaPill } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { EmptyState, Spinner } from '../../../components/ui/feedback'
import { Select, TextInput } from '../../../components/ui/form'
import { formatBytes } from '../../../components/ui/format'
import { Modal } from '../../../components/ui/Modal'

export function ImportPage() {
  const { data, error } = useSWR<UnmappedFolder[]>('library/import/unmapped')
  const [selected, setSelected] = useState<UnmappedFolder>()

  return (
    <Loadable data={data} error={error}>
      {(folders) => (
        <>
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
                </li>
              ))}
            </ul>
          )}
          <Modal open={!!selected} onClose={() => setSelected(undefined)} title="Import folder" size="lg">
            {selected && <MatchForm folder={selected} onDone={() => setSelected(undefined)} />}
          </Modal>
        </>
      )}
    </Loadable>
  )
}

function MatchForm({ folder, onDone }: { folder: UnmappedFolder; onDone: () => void }) {
  const guess = `${folder.guessTitle} ${folder.guessAuthor}`.trim() || folder.name
  const [text, setText] = useState(guess)
  const [query, setQuery] = useState(guess)
  const [picked, setPicked] = useState<string>()
  const [mediaType, setMediaType] = useState<MediaType>(folder.mediaType)
  const { data, error, isLoading } = useSWR<Page<BookDTO>>(query ? `search?${new URLSearchParams({ q: query, lang: 'all' })}` : null)
  const { busy, run } = useAction()

  function search(event: FormEvent) {
    event.preventDefault()
    setPicked(undefined)
    setQuery(text.trim())
  }

  async function submit() {
    if (await run('import', () => api.post('library/import', { path: folder.path, foreignId: picked, mediaType }), 'Folder imported')) onDone()
  }

  return (
    <div className="space-y-4">
      <p className="font-mono text-xs break-all text-gray-500">{folder.path}</p>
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
          <p className="p-4 text-gray-400">No matches. Try a different title.</p>
        ) : (
          <ul className="divide-y divide-gray-700">
            {data.results.map((book) => (
              <li key={book.foreignId}>
                <button
                  type="button"
                  aria-pressed={picked === book.foreignId}
                  onClick={() => setPicked(book.foreignId)}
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
      <div className="flex flex-wrap items-center justify-end gap-2">
        <Select aria-label="Media type" value={mediaType} onChange={(e) => setMediaType(e.target.value as MediaType)} className="mr-auto">
          {MEDIA_TYPES.map((type) => (
            <option key={type} value={type}>
              {MEDIA_LABELS[type]}
            </option>
          ))}
        </Select>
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
