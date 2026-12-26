import { ArrowUturnUpIcon, FolderIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import useSWR from 'swr'
import type { DirectoryListing } from '../../api/types'
import { Button } from '../ui/Button'
import { TextInput } from '../ui/form'
import { Loadable } from './Loadable'

interface FolderPickerProps {
  /** Folder to open first; the server default when empty. */
  start?: string
  onSelect: (path: string) => void
}

/** Browses the server's filesystem. */
export function FolderPicker({ start = '', onSelect }: FolderPickerProps) {
  const [path, setPath] = useState(start)
  const [typed, setTyped] = useState<string>()
  const { data, error } = useSWR<DirectoryListing>(`settings/filesystem?path=${encodeURIComponent(path)}`, { keepPreviousData: true })

  function open(next: string) {
    setTyped(undefined)
    setPath(next)
  }

  const current = typed ?? data?.path ?? path
  return (
    <div className="space-y-3">
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          open(current)
        }}
      >
        <TextInput aria-label="Path" value={current} onChange={(e) => setTyped(e.target.value)} />
        <Button type="submit" variant="secondary">
          Go
        </Button>
      </form>
      {error && data && <p className="text-red-300">This folder can't be read.</p>}
      <div className="h-64 overflow-y-auto rounded-md border border-gray-700">
        <Loadable data={data} error={error}>
          {(listing) => (
            <ul className="divide-y divide-gray-700">
              {listing.parent && listing.parent !== listing.path && (
                <li>
                  <button type="button" onClick={() => open(listing.parent)} className="flex w-full items-center gap-2 px-3 py-2 text-left hover:bg-gray-700">
                    <ArrowUturnUpIcon className="size-4" />
                    Parent folder
                  </button>
                </li>
              )}
              {(listing.directories ?? []).map((dir) => (
                <li key={dir.path}>
                  <button type="button" onClick={() => open(dir.path)} className="flex w-full items-center gap-2 px-3 py-2 text-left hover:bg-gray-700">
                    <FolderIcon className="size-4 shrink-0 text-indigo-400" />
                    <span className="truncate">{dir.name}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Loadable>
      </div>
      <div className="flex justify-end">
        <Button disabled={!data || typed !== undefined || !!error} onClick={() => data && onSelect(data.path)}>
          Select this folder
        </Button>
      </div>
    </div>
  )
}
