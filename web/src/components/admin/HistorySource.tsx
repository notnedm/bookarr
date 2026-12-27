import { NoSymbolIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { api } from '../../api/client'
import { Permission, type HistoryDTO } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { Button } from '../ui/Button'
import { Checkbox } from '../ui/form'
import { ConfirmDialog } from '../ui/Modal'
import { useAction } from './useAction'

/** A release title, linked to its page on the indexer when that is known. */
export function SourceLink({ title, url }: { title: string; url?: string }) {
  if (!url) return <>{title}</>
  return (
    <a href={url} target="_blank" rel="noopener noreferrer" className="underline decoration-gray-600 underline-offset-2 hover:text-white">
      {title}
    </a>
  )
}

/** The source column of a history event, with "Blocklist" for grabbed releases (§20.4). */
export function HistorySource({ item }: { item: HistoryDTO }) {
  const { can } = useAuth()
  const { busy, run } = useAction()
  const [open, setOpen] = useState(false)
  const [removeFiles, setRemoveFiles] = useState(false)
  const [search, setSearch] = useState(true)
  const title = item.sourceTitle || '—'
  const url = typeof item.data?.infoUrl === 'string' ? item.data.infoUrl : undefined

  function ask() {
    setRemoveFiles(false)
    setSearch(true)
    setOpen(true)
  }

  async function blocklist() {
    if (await run('blocklist', () => api.post(`history/${item.id}/blocklist`, { removeFiles, search }), 'Release blocklisted')) setOpen(false)
  }

  return (
    <span className="flex min-w-0 flex-1 items-start gap-2 text-gray-400">
      <span className="min-w-0 flex-1 break-all">
        <SourceLink title={title} url={url} />
      </span>
      {item.event === 'grabbed' && can(Permission.ManageLibrary) && item.data?.blocklisted === true && (
        <Button variant="ghost" size="sm" disabled>
          <NoSymbolIcon />
          Blocklisted
        </Button>
      )}
      {item.event === 'grabbed' && can(Permission.ManageLibrary) && item.data?.blocklisted !== true && (
        <>
          <Button variant="ghost" size="sm" aria-label={`Blocklist ${title}`} title="Blocklist" onClick={ask}>
            <NoSymbolIcon />
          </Button>
          <ConfirmDialog
            open={open}
            title="Blocklist release"
            confirmLabel="Blocklist"
            loading={busy === 'blocklist'}
            onClose={() => setOpen(false)}
            onConfirm={() => void blocklist()}
            message={
              <div className="space-y-3">
                <p className="break-all">{title}</p>
                <p>This release is never grabbed again for this book.</p>
                <Checkbox label="Remove imported files" description="Deletes the files this download added to the library." checked={removeFiles} onChange={(e) => setRemoveFiles(e.target.checked)} />
                <Checkbox label="Search again" description="Starts an automatic search for another release." checked={search} onChange={(e) => setSearch(e.target.checked)} />
              </div>
            }
          />
        </>
      )}
    </span>
  )
}
