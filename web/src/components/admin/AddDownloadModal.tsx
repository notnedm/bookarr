import { ArrowUpTrayIcon, DocumentIcon, LinkIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useState, type DragEvent, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, apiUrl, errorMessage } from '../../api/client'
import { revalidateAll, useDownloadClients } from '../../api/hooks'
import { MEDIA_LABELS, Permission, type MediaType, type Protocol } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { Button, type ButtonSize } from '../ui/Button'
import { Select, TextInput } from '../ui/form'
import { formatBytes } from '../ui/format'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'
import { clientProtocol } from './clientProtocol'
import { Field } from './Field'

interface AddDownloadButtonProps {
  /** API path of a book's or series' media, which has /manual below it. */
  path: string
  type: MediaType
  size?: ButtonSize
}

/** "Add download": a magnet link, URL or file supplied by hand. */
export function AddDownloadButton({ path, type, size = 'sm' }: AddDownloadButtonProps) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button size={size} variant="secondary" onClick={() => setOpen(true)}>
        <LinkIcon />
        Add download
      </Button>
      <Modal open={open} onClose={() => setOpen(false)} title={`Add ${MEDIA_LABELS[type].toLowerCase()} download`} size="lg">
        <AddDownloadForm path={path} onClose={() => setOpen(false)} />
      </Modal>
    </>
  )
}

/** What the input will turn out to be, when that can be told before sending it. */
function detectProtocol(link: string, file: File | undefined): Protocol | undefined {
  const name = file ? file.name : link.trim().split(/[?#]/)[0]
  if (!file && /^magnet:/i.test(link.trim())) return 'torrent'
  if (/\.torrent$/i.test(name)) return 'torrent'
  if (/\.nzb$/i.test(name)) return 'usenet'
  return undefined
}

async function send(path: string, body: FormData): Promise<void> {
  const response = await fetch(apiUrl(`${path}/manual`), { method: 'POST', credentials: 'same-origin', body })
  if (!response.ok) {
    const payload = (await response.json().catch(() => null)) as { error?: string } | null
    throw new ApiError(response.status, payload?.error ?? `Request failed (${response.status})`)
  }
}

function AddDownloadForm({ path, onClose }: { path: string; onClose: () => void }) {
  const [link, setLink] = useState('')
  const [file, setFile] = useState<File>()
  const [title, setTitle] = useState('')
  const [clientId, setClientId] = useState(0)
  const [dragging, setDragging] = useState(false)
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const navigate = useNavigate()
  const { can } = useAuth()
  // Clients are settings; without that permission the preferred client is used.
  const clients = useDownloadClients(can(Permission.ManageSettings)).data
  const protocol = detectProtocol(link, file)
  const choices = clients?.filter((c) => c.enabled && c.kind !== 'irc' && (!protocol || clientProtocol(c.kind) === protocol))
  // A choice the input has since ruled out falls back to automatic.
  const selected = choices?.some((c) => c.id === clientId) ? clientId : 0

  function drop(event: DragEvent) {
    event.preventDefault()
    setDragging(false)
    const dropped = event.dataTransfer.files[0]
    if (dropped) {
      setFile(dropped)
      setLink('')
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    const body = new FormData()
    if (file) body.set('file', file)
    else body.set(/^magnet:/i.test(link.trim()) ? 'magnet' : 'url', link.trim())
    if (selected) body.set('clientId', String(selected))
    if (title.trim()) body.set('title', title.trim())
    setBusy(true)
    try {
      await send(path, body)
    } catch (e) {
      toast.error(errorMessage(e))
      setBusy(false)
      return
    }
    toast.success('Sent to the download client')
    void revalidateAll()
    onClose()
    void navigate('/activity/queue')
  }

  return (
    // The whole form takes drops, so that a near miss does not open the file in the browser.
    <form
      onSubmit={submit}
      onDragOver={(e) => {
        e.preventDefault()
        setDragging(true)
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false)
      }}
      onDrop={drop}
      className="space-y-4"
    >
      <Field label="Magnet link or URL" hint="A magnet link, or a link to a .torrent or .nzb file.">
        <TextInput placeholder="magnet:?xt=urn:btih:…" disabled={!!file} value={link} onChange={(e) => setLink(e.target.value)} />
      </Field>

      {file ? (
        <div className="flex items-center gap-3 rounded-lg border border-gray-600 bg-gray-700/40 px-4 py-3">
          <DocumentIcon className="size-5 shrink-0 text-indigo-400" />
          <span className="min-w-0 flex-1 break-all text-gray-100">{file.name}</span>
          <span className="text-xs whitespace-nowrap text-gray-400">{formatBytes(file.size)}</span>
          <Button variant="ghost" size="sm" aria-label="Remove file" onClick={() => setFile(undefined)}>
            <XMarkIcon />
          </Button>
        </div>
      ) : (
        <label
          className={`flex cursor-pointer flex-col items-center gap-2 rounded-lg border-2 border-dashed px-4 py-6 text-center transition focus-within:border-indigo-500 hover:border-indigo-500 ${
            dragging ? 'border-indigo-500 bg-indigo-500/10' : 'border-gray-600'
          }`}
        >
          <ArrowUpTrayIcon className="size-7 text-gray-400" />
          <span className="text-gray-300">Drop a .torrent or .nzb file here, or choose one</span>
          <input
            type="file"
            accept=".torrent,.nzb"
            className="sr-only"
            onChange={(e) => {
              setFile(e.target.files?.[0])
              setLink('')
            }}
          />
        </label>
      )}

      {choices && (
        <Field label="Download client" hint={protocol && choices.length === 0 ? `No enabled ${protocol} client.` : undefined}>
          <Select className="w-full" value={selected} onChange={(e) => setClientId(Number(e.target.value))}>
            <option value={0}>Automatic</option>
            {choices.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </Select>
        </Field>
      )}
      <Field label="Title" hint="Optional; taken from the link or file when empty.">
        <TextInput value={title} onChange={(e) => setTitle(e.target.value)} />
      </Field>

      <div className="flex flex-wrap justify-end gap-2 pt-2">
        <Button variant="secondary" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" loading={busy} disabled={!file && !link.trim()}>
          Add download
        </Button>
      </div>
    </form>
  )
}
