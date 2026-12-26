import { ServerIcon } from '@heroicons/react/24/outline'
import useSWR from 'swr'
import { api, errorMessage } from '../../../api/client'
import { useAuthMethodEnabled } from '../../../api/hooks'
import { Permission, type PlexServer, type PlexSettings } from '../../../api/types'
import { EnvHint } from '../../../components/admin/EnvHint'
import { ImportPlexUsersButton } from '../../../components/admin/ImportPlexUsersButton'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { useAuth } from '../../../auth/AuthProvider'
import { Badge } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { Skeleton } from '../../../components/ui/feedback'
import { SettingsRow, SettingsSection } from '../../../components/ui/settings'

export function PlexSettingsPage() {
  const current = useSWR<PlexSettings>('settings/plex')
  const servers = useSWR<PlexServer[]>('settings/plex/servers')
  const { busy, run } = useAction()
  const { can } = useAuth()
  const plexEnabled = useAuthMethodEnabled('plex')

  return (
    <Loadable data={current.data} error={current.error}>
      {(plex) => (
        <SettingsSection title="Plex" description="Users with access to the selected server can sign in.">
          <SettingsRow label="Current server">
            {plex.machineId ? <p className="font-medium text-white">{plex.serverName || plex.machineId}</p> : <p className="text-yellow-300">No server selected.</p>}
            <EnvHint vars={[plex.envManaged?.includes('machineId') ? 'BOOKARR__PLEX__MACHINEID' : undefined]} />
          </SettingsRow>
          <SettingsRow label="Server" description="Servers available to the owner's Plex account.">
            {servers.data ? (
              servers.data.length === 0 ? (
                <p className="text-sm text-gray-400">No Plex servers found on this account.</p>
              ) : (
                <ul className="divide-y divide-gray-700 rounded-lg border border-gray-700">
                  {servers.data.map((server) => (
                    <li key={server.machineId} className="flex items-center gap-3 p-3">
                      <ServerIcon className="size-5 shrink-0 text-gray-400" />
                      <span className="min-w-0 flex-1 truncate text-sm text-gray-200">{server.name}</span>
                      {server.owned && <Badge>Owned</Badge>}
                      {server.machineId === plex.machineId ? (
                        <Badge color="green">Selected</Badge>
                      ) : (
                        <Button
                          size="sm"
                          loading={busy === server.machineId}
                          disabled={!!busy || plex.envManaged?.includes('machineId')}
                          onClick={() => void run(server.machineId, () => api.put('settings/plex', { machineId: server.machineId }), `Using ${server.name}`)}
                        >
                          Use
                        </Button>
                      )}
                    </li>
                  ))}
                </ul>
              )
            ) : servers.error ? (
              <div className="space-y-2">
                <p className="text-sm text-red-300">{errorMessage(servers.error)}</p>
                <Button variant="secondary" size="sm" onClick={() => void servers.mutate()}>
                  Try again
                </Button>
              </div>
            ) : (
              <Skeleton className="h-12" />
            )}
          </SettingsRow>
          {plexEnabled && can(Permission.ManageUsers) && (
            <SettingsRow label="Users" description="Create accounts for everyone your server is shared with.">
              <ImportPlexUsersButton variant="secondary" />
            </SettingsRow>
          )}
        </SettingsSection>
      )}
    </Loadable>
  )
}
