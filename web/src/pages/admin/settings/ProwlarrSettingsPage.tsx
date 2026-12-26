import { ArrowPathIcon, LinkIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import { api } from '../../../api/client'
import { useDownloadClients, useProwlarrIndexers } from '../../../api/hooks'
import { isUsenetKind, type ProwlarrIndexer, type ProwlarrSettings, type ProwlarrSyncResult } from '../../../api/types'
import { CATEGORY_NAMES, categoryColor } from '../../../components/admin/categories'
import { EnvHint } from '../../../components/admin/EnvHint'
import { Loadable } from '../../../components/admin/Loadable'
import { SettingsForm } from '../../../components/admin/SettingsForm'
import { TagInput } from '../../../components/admin/TagInput'
import { useAction } from '../../../components/admin/useAction'
import { useSettings } from '../../../components/admin/useSettings'
import { Badge, ProtocolPill } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { EmptyState } from '../../../components/ui/feedback'
import { TextInput, Toggle } from '../../../components/ui/form'
import { SettingsRow } from '../../../components/ui/settings'
import { Table, TBody, Td, Th, THead, Tr } from '../../../components/ui/Table'
import { useToast } from '../../../components/ui/Toast'

const PRIVACY: Record<ProwlarrIndexer['privacy'], string> = { public: 'Public', semiPrivate: 'Semi-private', private: 'Private' }

export function ProwlarrSettingsPage() {
  const settings = useSettings<ProwlarrSettings>('settings/prowlarr', 'Saved — syncing indexers…')
  const { set, isEnvManaged, envVar, saved } = settings
  const clients = useDownloadClients().data
  const noUsenetClient = clients !== undefined && !clients.some((client) => isUsenetKind(client.kind) && client.enabled)
  const { busy, run } = useAction()
  const toast = useToast()

  const test = (url: string, apiKey: string) =>
    run(
      'test',
      async () => {
        const { version } = await api.post<{ version: string }>('settings/prowlarr/test', { url, apiKey })
        toast.success(`Connected to Prowlarr ${version}`)
      },
      undefined,
      false,
    )

  return (
    <>
      <SettingsForm title="Prowlarr" description="Connect Prowlarr once and its indexers are imported and kept in sync." settings={settings}>
        {(value) => (
          <>
            <SettingsRow label="URL" htmlFor="prowlarrUrl">
              <TextInput id="prowlarrUrl" type="url" placeholder="http://prowlarr:9696" disabled={isEnvManaged('url')} value={value.url} onChange={(e) => set({ url: e.target.value })} />
              <EnvHint vars={[envVar('url')]} />
            </SettingsRow>
            <SettingsRow label="API key" htmlFor="prowlarrApiKey" description="Found in Prowlarr under Settings → General.">
              <div className="flex gap-2">
                <TextInput
                  id="prowlarrApiKey"
                  type="password"
                  autoComplete="new-password"
                  disabled={isEnvManaged('apiKey')}
                  value={value.apiKey}
                  onChange={(e) => set({ apiKey: e.target.value })}
                  className="min-w-0"
                />
                <Button variant="secondary" loading={busy === 'test'} disabled={!value.url || !value.apiKey} onClick={() => void test(value.url, value.apiKey)}>
                  Test
                </Button>
              </div>
              <EnvHint vars={[envVar('apiKey')]} />
            </SettingsRow>
            <SettingsRow label="Keep indexers in sync" description="Import changes from Prowlarr on a schedule.">
              <Toggle label="Keep indexers in sync" disabled={isEnvManaged('syncEnabled')} checked={value.syncEnabled} onChange={(syncEnabled) => set({ syncEnabled })} />
              <EnvHint vars={[envVar('syncEnabled')]} />
            </SettingsRow>
            <SettingsRow label="Sync interval (minutes)" htmlFor="syncInterval">
              <TextInput
                id="syncInterval"
                type="number"
                required
                min={1}
                disabled={isEnvManaged('syncIntervalMinutes')}
                value={value.syncIntervalMinutes}
                onChange={(e) => set({ syncIntervalMinutes: Number(e.target.value) })}
                className="max-w-32"
              />
              <EnvHint vars={[envVar('syncIntervalMinutes')]} />
            </SettingsRow>
            <SettingsRow label="Tags" htmlFor="prowlarrTags" description="Only sync indexers with one of these Prowlarr tags. Empty syncs all.">
              <TagInput id="prowlarrTags" placeholder="Add a tag" disabled={isEnvManaged('tags')} value={value.tags ?? []} onChange={(tags) => set({ tags })} />
              <EnvHint vars={[envVar('tags')]} />
            </SettingsRow>
            <SettingsRow label="Include usenet" description="Sync usenet indexers too (needs a usenet client)">
              <div className="flex flex-wrap items-center gap-3">
                <Toggle label="Include usenet" disabled={isEnvManaged('includeUsenet')} checked={value.includeUsenet} onChange={(includeUsenet) => set({ includeUsenet })} />
                {value.includeUsenet && noUsenetClient && (
                  <Link to="/settings/download-clients">
                    <Badge color="yellow">No enabled usenet client</Badge>
                  </Link>
                )}
              </div>
              <EnvHint vars={[envVar('includeUsenet')]} />
            </SettingsRow>
          </>
        )}
      </SettingsForm>
      {saved &&
        (saved.url && saved.apiKey ? (
          <ProwlarrIndexers syncEnabled={saved.syncEnabled} unsaved={settings.dirty} />
        ) : (
          <EmptyState icon={LinkIcon} title="Prowlarr is not connected" description="Connect Prowlarr once and Bookarr imports every indexer that carries book categories." />
        ))}
    </>
  )
}

function ProwlarrIndexers({ syncEnabled, unsaved }: { syncEnabled: boolean; unsaved: boolean }) {
  const { data, error } = useProwlarrIndexers(true, syncEnabled)
  const { busy, run } = useAction()
  const toast = useToast()

  const sync = () =>
    run('sync', async () => {
      const { added, updated, removed } = await api.post<ProwlarrSyncResult>('settings/prowlarr/sync')
      toast.success(`Sync complete: ${added} added, ${updated} updated, ${removed} removed`)
    })

  return (
    <section className="py-6">
      <div className="mb-4 flex items-center justify-between gap-3">
        <h2 className="text-xl font-bold text-white">Prowlarr indexers</h2>
        <Button loading={!!busy} disabled={unsaved} onClick={() => void sync()}>
          <ArrowPathIcon />
          Sync now
        </Button>
      </div>
      <Loadable data={data} error={error}>
        {(indexers) =>
          indexers.length === 0 ? (
            <p className="text-sm text-yellow-300">Prowlarr has no indexers yet.</p>
          ) : (
            <Table>
              <THead>
                <Tr>
                  <Th>Name</Th>
                  <Th>Protocol</Th>
                  <Th>Privacy</Th>
                  <Th>Tags</Th>
                  <Th>Book categories</Th>
                  <Th>Status</Th>
                </Tr>
              </THead>
              <TBody>
                {indexers.map((indexer) => (
                  <Tr key={indexer.id}>
                    <Td className="font-medium whitespace-nowrap text-white">{indexer.name}</Td>
                    <Td>
                      <ProtocolPill protocol={indexer.protocol} />
                    </Td>
                    <Td className="whitespace-nowrap">{PRIVACY[indexer.privacy] ?? indexer.privacy}</Td>
                    <Td>{indexer.tags?.join(', ') || '—'}</Td>
                    <Td>
                      <div className="flex min-w-40 flex-wrap gap-1">
                        {indexer.bookCategories?.length
                          ? indexer.bookCategories.map((category) => (
                              <Badge key={category} color={categoryColor(category)}>
                                {category} {CATEGORY_NAMES[category]}
                              </Badge>
                            ))
                          : '—'}
                      </div>
                    </Td>
                    <Td>
                      {indexer.bookarrIndexerId ? (
                        <Link to="/settings/indexers">
                          <Badge color="green">Synced</Badge>
                        </Link>
                      ) : (
                        <div className="min-w-40">
                          <Badge>Not synced</Badge>
                          <p className="mt-1 text-xs text-gray-400">{indexer.reason || 'Waiting for the next sync'}</p>
                        </div>
                      )}
                    </Td>
                  </Tr>
                ))}
              </TBody>
            </Table>
          )
        }
      </Loadable>
    </section>
  )
}
