import { Cog6ToothIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { useDownloadClients, useIndexers, useRootFolders } from '../../api/hooks'
import { Permission } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'

const DISMISSED_KEY = 'bookarr.setupBannerDismissed'

/** Points admins at whatever is still missing before downloads can work. */
export function SetupBanner() {
  const { can } = useAuth()
  const [dismissed, setDismissed] = useState(() => sessionStorage.getItem(DISMISSED_KEY) === '1')
  const enabled = !dismissed && can(Permission.ManageSettings)
  const folders = useRootFolders(enabled).data
  const indexers = useIndexers(enabled).data
  const clients = useDownloadClients(enabled).data

  if (!enabled) return null
  const missing = [
    folders?.length === 0 && ['/settings/media-management', 'Add a root folder'],
    indexers?.length === 0 && ['/settings/indexers', 'Add an indexer'],
    clients?.length === 0 && ['/settings/download-clients', 'Add a download client'],
  ].filter((step) => !!step)
  if (missing.length === 0) return null

  return (
    <aside className="mb-6 flex items-start gap-3 rounded-xl border border-indigo-500 bg-indigo-600/20 p-4 text-sm">
      <Cog6ToothIcon className="size-6 shrink-0 text-indigo-300" />
      <div className="flex-1">
        <p className="font-semibold text-white">Finish setting up</p>
        <ul className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
          {missing.map(([to, label]) => (
            <li key={to}>
              <Link to={to} className="text-indigo-300 underline hover:text-white">
                {label}
              </Link>
            </li>
          ))}
        </ul>
      </div>
      <button
        type="button"
        aria-label="Dismiss"
        onClick={() => {
          sessionStorage.setItem(DISMISSED_KEY, '1')
          setDismissed(true)
        }}
        className="text-gray-400 hover:text-white"
      >
        <XMarkIcon className="size-5" />
      </button>
    </aside>
  )
}
