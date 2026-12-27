import { ArrowUpTrayIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react'
import { apiUrl } from '../../api/client'
import { revalidateAll } from '../../api/hooks'
import { MEDIA_LABELS, type MediaType, type UploadTarget } from '../../api/types'
import { Button } from '../ui/Button'
import { formatBytes } from '../ui/format'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'

// Mirrors the server's allow-list (§20.3).
const EXTENSIONS: Record<MediaType, string[]> = {
  ebook: ['epub', 'azw3', 'azw', 'mobi', 'pdf', 'cbz', 'cbr', 'fb2', 'kepub', 'txt'],
  audiobook: ['m4b', 'm4a', 'mp3', 'flac', 'ogg', 'opus', 'aac', 'wav', 'jpg', 'jpeg', 'png', 'cue', 'nfo'],
}

interface Picked {
  file: File
  /** Path within the picked or dropped folder, else the file name. */
  path: string
}

function allowed(type: MediaType, name: string) {
  return EXTENSIONS[type].includes(name.slice(name.lastIndexOf('.') + 1).toLowerCase())
}

/** The files below a dropped entry; dataTransfer.files does not look into folders. */
async function walk(entry: FileSystemEntry): Promise<Picked[]> {
  const path = entry.fullPath.replace(/^\//, '')
  if (entry.isFile) {
    // isFile is the DOM's only discriminator; the lib types do not narrow on it.
    const fileEntry = entry as FileSystemFileEntry
    const file = await new Promise<File>((resolve, reject) => fileEntry.file(resolve, reject))
    return [{ file, path }]
  }
  const directory = entry as FileSystemDirectoryEntry
  const reader = directory.createReader()
  const out: Picked[] = []
  for (;;) {
    // Directories are listed in batches, ending with an empty one.
    const batch = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject))
    if (batch.length === 0) return out
    for (const child of batch) out.push(...(await walk(child)))
  }
}

interface UploadModalProps {
  open: boolean
  onClose: () => void
  mediaType: MediaType
  /** The book to upload to; without one, files can be picked but not sent. */
  target: UploadTarget | undefined
  /** Extra fields shown above the drop zone. */
  children?: ReactNode
}

export function UploadModal({ open, onClose, ...props }: UploadModalProps) {
  // A click outside must not abort a running upload; Cancel does that.
  const sending = useRef(false)
  return (
    <Modal open={open} onClose={() => !sending.current && onClose()} title={`Upload ${MEDIA_LABELS[props.mediaType].toLowerCase()} files`} size="lg">
      <UploadForm {...props} sending={sending} onClose={onClose} />
    </Modal>
  )
}

function UploadForm({ mediaType, target, children, sending, onClose }: Omit<UploadModalProps, 'open'> & { sending: { current: boolean } }) {
  const [picked, setPicked] = useState<Picked[]>([])
  const [progress, setProgress] = useState<number>()
  const [error, setError] = useState<string>()
  const [dragging, setDragging] = useState(false)
  const request = useRef<XMLHttpRequest>(null)
  const toast = useToast()
  const busy = progress !== undefined
  const files = picked.filter((p) => allowed(mediaType, p.file.name))
  const rejected = picked.filter((p) => !allowed(mediaType, p.file.name))

  // Closing the dialog aborts whatever is still being sent.
  useEffect(
    () => () => {
      sending.current = false
      request.current?.abort()
    },
    [sending],
  )

  function add(more: Picked[]) {
    setError(undefined)
    setPicked((list) => {
      const known = new Set(list.map((p) => p.path))
      // Hidden files such as .DS_Store come along with folders.
      return [...list, ...more.filter((p) => !p.file.name.startsWith('.') && !known.has(p.path))]
    })
  }

  function choose(list: FileList | null) {
    add(Array.from(list ?? [], (file) => ({ file, path: file.webkitRelativePath || file.name })))
  }

  async function drop(event: DragEvent) {
    event.preventDefault()
    setDragging(false)
    if (busy) return
    // Entries must be taken before the first await empties the transfer.
    const entries = Array.from(event.dataTransfer.items, (item) => item.webkitGetAsEntry()).filter((e) => e !== null)
    try {
      add((await Promise.all(entries.map(walk))).flat())
    } catch {
      setError('Could not read the dropped files')
    }
  }

  function finish(message?: string) {
    sending.current = false
    request.current = null
    setProgress(undefined)
    setError(message)
  }

  function upload() {
    if (!target) return
    const form = new FormData()
    // The server needs the text fields before the files.
    form.append('mediaType', mediaType)
    if ('bookId' in target) form.append('bookId', String(target.bookId))
    else {
      form.append('foreignId', target.foreignId)
      form.append('providerIds', JSON.stringify(target.providerIds))
    }
    const count = new Map<string, number>()
    for (const { file } of files) count.set(file.name.toLowerCase(), (count.get(file.name.toLowerCase()) ?? 0) + 1)
    // Same-named tracks of several discs keep their folder, and with it their order.
    for (const { file, path } of files) form.append('files', file, count.get(file.name.toLowerCase())! > 1 ? path.replaceAll('/', ' - ') : file.name)

    const xhr = new XMLHttpRequest()
    request.current = xhr
    sending.current = true
    xhr.open('POST', apiUrl('library/upload'))
    xhr.upload.onprogress = (e) => e.lengthComputable && setProgress(e.loaded / e.total)
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        finish()
        toast.success('Files imported')
        void revalidateAll()
        onClose()
        return
      }
      let message = `Upload failed (${xhr.status})`
      try {
        const body: unknown = JSON.parse(xhr.responseText)
        if (body && typeof body === 'object' && 'error' in body && typeof body.error === 'string') message = body.error
      } catch {
        // A proxy's error page: the status says enough.
      }
      finish(message)
    }
    xhr.onerror = () => finish('Upload failed: the connection was closed. The files may exceed the server or proxy size limit.')
    setError(undefined)
    setProgress(0)
    xhr.send(form)
  }

  const inputs = (folder: boolean) => (
    <label className={`inline-flex cursor-pointer items-center rounded-md border border-gray-600 px-3 py-1.5 font-medium text-gray-100 focus-within:outline-2 focus-within:outline-indigo-400 hover:bg-gray-700 ${busy ? 'pointer-events-none opacity-50' : ''}`}>
      {folder ? 'Choose folder' : 'Choose files'}
      <input
        type="file"
        multiple
        disabled={busy}
        className="sr-only"
        accept={folder ? undefined : EXTENSIONS[mediaType].map((e) => `.${e}`).join(',')}
        {...(folder ? { webkitdirectory: '' } : {})}
        onChange={(e) => {
          choose(e.target.files)
          e.target.value = ''
        }}
      />
    </label>
  )

  return (
    <div className="space-y-4">
      {children}
      <div
        onDragOver={(e) => {
          e.preventDefault()
          setDragging(true)
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => void drop(e)}
        className={`flex flex-col items-center gap-3 rounded-lg border-2 border-dashed p-6 text-center ${dragging ? 'border-indigo-400 bg-indigo-950/40' : 'border-gray-600'}`}
      >
        <ArrowUpTrayIcon className="size-8 text-gray-500" aria-hidden="true" />
        <p className="text-gray-400">Drop files here</p>
        <div className="flex flex-wrap justify-center gap-2">
          {inputs(false)}
          {mediaType === 'audiobook' && inputs(true)}
        </div>
      </div>

      {files.length > 0 && (
        <ul className="max-h-48 divide-y divide-gray-700 overflow-y-auto rounded-lg border border-gray-700">
          {files.map((p) => (
            <li key={p.path} className="flex items-center gap-2 px-3 py-1.5">
              <span className="min-w-0 flex-1 break-all">{p.path}</span>
              <span className="text-xs whitespace-nowrap text-gray-500">{formatBytes(p.file.size)}</span>
              <Button variant="ghost" size="sm" aria-label={`Remove ${p.path}`} disabled={busy} onClick={() => setPicked((list) => list.filter((o) => o !== p))}>
                <XMarkIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}
      {rejected.length > 0 && (
        <p className="max-h-24 overflow-y-auto break-all text-amber-300">
          Not uploaded (file type not allowed): {rejected.map((p) => p.path).join(', ')}
        </p>
      )}
      {error && (
        <p role="alert" className="text-red-300">
          {error}
        </p>
      )}
      {busy && (
        <div>
          <progress className="h-2 w-full accent-indigo-500" max={1} value={progress} aria-label="Upload progress" />
          <p className="text-gray-400">{progress < 1 ? `Uploading… ${Math.floor(progress * 100)}%` : 'Importing…'}</p>
        </div>
      )}

      <div className="flex flex-wrap items-center justify-end gap-2">
        {files.length > 0 && <span className="mr-auto text-gray-400">{formatBytes(files.reduce((sum, p) => sum + p.file.size, 0))}</span>}
        <Button
          variant="secondary"
          onClick={() => {
            request.current?.abort()
            finish()
            onClose()
          }}
        >
          Cancel
        </Button>
        <Button loading={busy} disabled={!target || files.length === 0} onClick={upload}>
          Upload
        </Button>
      </div>
    </div>
  )
}

/** "Upload files" on a library book's media card (§20.3). */
export function UploadFilesButton({ bookId, type }: { bookId: number; type: MediaType }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button size="sm" variant="secondary" onClick={() => setOpen(true)}>
        <ArrowUpTrayIcon />
        Upload files
      </Button>
      <UploadModal open={open} onClose={() => setOpen(false)} mediaType={type} target={{ bookId }} />
    </>
  )
}
