import { ArrowPathIcon, MagnifyingGlassIcon, PencilSquareIcon, PlusIcon, TrashIcon, UserIcon } from '@heroicons/react/24/outline'
import { useState, type FormEvent } from 'react'
import useSWR from 'swr'
import { api } from '../../api/client'
import { useQualityProfiles, useRootFolders } from '../../api/hooks'
import { MEDIA_LABELS, MEDIA_TYPES, Permission, type BookDTO, type HistoryDTO, type MediaFileDTO, type MediaType } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { AddDownloadButton } from './AddDownloadModal'
import { HistorySource } from './HistorySource'
import { UploadFilesButton } from './UploadFilesModal'
import { MediaPill, StatusBadge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Checkbox, Select, Toggle } from '../ui/form'
import { formatBytes, formatRelativeTime } from '../ui/format'
import { ConfirmDialog } from '../ui/Modal'
import { EventBadge } from './EventBadge'
import { ReleasesModal } from './ReleasesModal'
import { RenameFilesModal } from './RenameFilesModal'
import { useAction } from './useAction'

/** Library management for one book. */
export function ManageBook({ book }: { book: BookDTO }) {
  const inLibrary = book.id !== undefined && MEDIA_TYPES.some((t) => book.media[t].mediaId)
  return (
    <section id="manage" className="mt-8">
      <h2 className="mb-3 text-xl font-bold text-white">Manage</h2>
      {inLibrary && book.id ? <Managed book={book} bookId={book.id} /> : <AddToLibrary book={book} />}
    </section>
  )
}

function AddToLibrary({ book }: { book: BookDTO }) {
  const [types, setTypes] = useState<MediaType[]>(() => (book.audiobook ? [...MEDIA_TYPES] : ['ebook']))
  const [monitored, setMonitored] = useState(true)
  const [search, setSearch] = useState(true)
  const { busy, run } = useAction()

  function submit(event: FormEvent) {
    event.preventDefault()
    // Pins the records on screen, so the server cannot resolve to another edition.
    const providerIds = { openLibraryId: book.openLibraryId, hardcoverId: book.hardcoverId, googleId: book.googleId, asin: book.audiobook?.asin }
    void run('add', () => api.post('library', { foreignId: book.foreignId, mediaTypes: types, monitored, search, providerIds }), `Added "${book.title}"`)
  }

  return (
    <form onSubmit={submit} className="rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
      <div className="flex flex-wrap gap-6">
        {MEDIA_TYPES.map((type) => (
          <Checkbox
            key={type}
            label={MEDIA_LABELS[type]}
            checked={types.includes(type)}
            onChange={(e) => setTypes((list) => (e.target.checked ? [...list, type] : list.filter((t) => t !== type)))}
          />
        ))}
        <Checkbox label="Monitored" checked={monitored} onChange={(e) => setMonitored(e.target.checked)} />
        <Checkbox label="Search now" checked={search} onChange={(e) => setSearch(e.target.checked)} />
      </div>
      <Button type="submit" className="mt-4" loading={!!busy} disabled={types.length === 0}>
        <PlusIcon />
        Add to library
      </Button>
    </form>
  )
}

function Managed({ book, bookId }: { book: BookDTO; bookId: number }) {
  const history = useSWR<HistoryDTO[]>(`library/${bookId}/history`)
  const { busy, run } = useAction()
  const [removing, setRemoving] = useState(false)
  const [renaming, setRenaming] = useState(false)
  const [deleteFiles, setDeleteFiles] = useState(false)

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        {MEDIA_TYPES.map((type) => (
          <MediaCard key={type} book={book} bookId={bookId} type={type} history={history.data?.filter((h) => h.mediaType === type)} />
        ))}
      </div>

      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-red-900/60 bg-red-950/20 p-4">
        <p className="font-semibold text-red-300">Danger zone</p>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" loading={busy === 'refresh'} disabled={!!busy} onClick={() => void run('refresh', () => api.post(`library/${bookId}/refresh`), 'Metadata refreshed')}>
            <ArrowPathIcon />
            Refresh metadata
          </Button>
          <Button variant="secondary" disabled={!!busy} onClick={() => setRenaming(true)}>
            <PencilSquareIcon />
            Rename files
          </Button>
          <Button
            variant="danger"
            onClick={() => {
              setDeleteFiles(false)
              setRemoving(true)
            }}
          >
            <TrashIcon />
            Remove from library
          </Button>
        </div>
      </div>

      <RenameFilesModal bookId={bookId} open={renaming} onClose={() => setRenaming(false)} />
      <ConfirmDialog
        open={removing}
        title="Remove from library"
        confirmLabel="Remove"
        loading={busy === 'remove'}
        onClose={() => setRemoving(false)}
        onConfirm={async () => {
          if (await run('remove', () => api.del(`library/${bookId}${deleteFiles ? '?deleteFiles=1' : ''}`), 'Removed from library')) setRemoving(false)
        }}
        message={
          <div className="space-y-3">
            <p>Remove "{book.title}" from the library?</p>
            <Checkbox label="Also delete files" checked={deleteFiles} onChange={(e) => setDeleteFiles(e.target.checked)} />
          </div>
        }
      />
    </div>
  )
}

interface MediaCardProps {
  book: BookDTO
  bookId: number
  type: MediaType
  history: HistoryDTO[] | undefined
}

function MediaCard({ book, bookId, type, history }: MediaCardProps) {
  const media = book.media[type]
  const { can } = useAuth()
  // Profiles and root folders are settings; without that permission the current values are kept.
  const settings = can(Permission.ManageSettings)
  const profiles = useQualityProfiles(settings).data?.filter((p) => p.mediaType === type)
  const folders = useRootFolders(settings).data?.filter((f) => f.mediaType === type)
  const { busy, run } = useAction()
  const [interactive, setInteractive] = useState(false)
  const [deleting, setDeleting] = useState<MediaFileDTO>()
  const path = `library/${bookId}/media/${type}`
  const files = media.files ?? []

  function update(patch: { monitored?: boolean; qualityProfileId?: number; rootFolderId?: number }, done: string) {
    const body = {
      monitored: media.monitored,
      qualityProfileId: media.qualityProfileId ?? profiles?.find((p) => p.isDefault)?.id ?? 0,
      rootFolderId: media.rootFolderId ?? folders?.find((f) => f.isDefault)?.id ?? 0,
      ...patch,
    }
    void run('update', () => api.put(path, body), done)
  }

  const header = (
    <header className="flex items-center justify-between gap-2">
      <h3 className="flex items-center gap-2 font-bold text-white">
        {MEDIA_LABELS[type]}
        <MediaPill type={type} />
      </h3>
      <StatusBadge status={media.status} />
    </header>
  )

  if (!media.mediaId) {
    return (
      <div className="rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
        {header}
        <p className="my-3 text-sm text-gray-400">Not tracked in the library.</p>
        <Button loading={!!busy} onClick={() => update({ monitored: true }, `${MEDIA_LABELS[type]} added`)}>
          <PlusIcon />
          Add {MEDIA_LABELS[type].toLowerCase()}
        </Button>
      </div>
    )
  }

  return (
    <div className="space-y-4 rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
      {header}

      <div className="flex items-center justify-between gap-3 text-sm">
        <span>Monitored</span>
        <Toggle
          label={`Monitor ${MEDIA_LABELS[type]}`}
          checked={media.monitored}
          disabled={!!busy}
          onChange={(monitored) => update({ monitored }, monitored ? 'Monitoring' : 'No longer monitored')}
        />
      </div>
      {profiles && (
        <label className="flex items-center justify-between gap-3 text-sm">
          <span>Quality profile</span>
          <Select value={media.qualityProfileId ?? 0} disabled={!!busy} onChange={(e) => update({ qualityProfileId: Number(e.target.value) }, 'Profile updated')} className="min-w-0">
            {!media.qualityProfileId && <option value={0}>Not set</option>}
            {profiles.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </Select>
        </label>
      )}
      {folders && (
        <label className="flex items-center justify-between gap-3 text-sm">
          <span className="shrink-0">Root folder</span>
          <Select value={media.rootFolderId ?? 0} disabled={!!busy} onChange={(e) => update({ rootFolderId: Number(e.target.value) }, 'Root folder updated')} className="min-w-0">
            {!media.rootFolderId && <option value={0}>Not set</option>}
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {f.path}
              </option>
            ))}
          </Select>
        </label>
      )}
      {media.path && <p className="font-mono text-xs break-all text-gray-500">{media.path}</p>}

      <div className="flex flex-wrap gap-2">
        <Button size="sm" loading={busy === 'search'} disabled={!!busy} onClick={() => void run('search', () => api.post(`${path}/search`), 'Automatic search started')}>
          <MagnifyingGlassIcon />
          Automatic search
        </Button>
        <Button size="sm" variant="secondary" onClick={() => setInteractive(true)}>
          <UserIcon />
          Interactive search
        </Button>
        <AddDownloadButton path={path} type={type} />
        <UploadFilesButton bookId={bookId} type={type} />
      </div>

      <div>
        <h4 className="mb-1 text-sm font-semibold text-gray-300">Files</h4>
        {files.length === 0 ? (
          <p className="text-sm text-gray-500">No files.</p>
        ) : (
          <ul className="max-h-48 divide-y divide-gray-700 overflow-y-auto rounded-lg border border-gray-700">
            {files.map((file) => (
              <li key={file.id} className="flex items-center gap-2 px-3 py-1.5">
                <span className="min-w-0 flex-1 text-sm break-all">{file.relativePath}</span>
                <span className="text-xs whitespace-nowrap text-gray-500">{formatBytes(file.size)}</span>
                <Button variant="ghost" size="sm" aria-label={`Delete ${file.name}`} onClick={() => setDeleting(file)}>
                  <TrashIcon />
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>

      <div>
        <h4 className="mb-1 text-sm font-semibold text-gray-300">History</h4>
        {!history?.length ? (
          <p className="text-sm text-gray-500">No history yet.</p>
        ) : (
          <ul className="max-h-48 space-y-2 overflow-y-auto">
            {history.map((item) => (
              <li key={item.id} className="flex items-start gap-2 text-xs">
                <EventBadge event={item.event} />
                <HistorySource item={item} />
                <time className="whitespace-nowrap text-gray-500">{formatRelativeTime(item.createdAt)}</time>
              </li>
            ))}
          </ul>
        )}
      </div>

      <ReleasesModal path={path} type={type} open={interactive} onClose={() => setInteractive(false)} />
      <ConfirmDialog
        open={!!deleting}
        title="Delete file"
        message={<span className="break-all">Delete {deleting?.name} from disk?</span>}
        confirmLabel="Delete"
        loading={busy === 'file'}
        onClose={() => setDeleting(undefined)}
        onConfirm={async () => {
          if (deleting && (await run('file', () => api.del(`files/${deleting.id}`), 'File deleted'))) setDeleting(undefined)
        }}
      />
    </div>
  )
}
