import { useDownloadClients } from '../../../api/hooks'
import type { DownloadClient } from '../../../api/types'
import { Field } from '../../../components/admin/Field'
import { Services } from '../../../components/admin/Services'
import { Checkbox, Select, TextInput } from '../../../components/ui/form'

const DEFAULT_PORTS: Record<DownloadClient['kind'], number> = { transmission: 9091, qbittorrent: 8080, sabnzbd: 8080 }

const NEW_CLIENT: DownloadClient = {
  id: 0,
  name: '',
  kind: 'transmission',
  host: '',
  port: DEFAULT_PORTS.transmission,
  useTls: false,
  urlBase: '',
  username: '',
  password: '',
  apiKey: '',
  label: 'bookarr',
  downloadDir: '',
  remotePath: '',
  localPath: '',
  enabled: true,
  priority: 1,
  removeOnImport: false,
}

export function DownloadClientsPage() {
  const { data, error } = useDownloadClients()
  return (
    <Services<DownloadClient>
      title="Download clients"
      noun="download client"
      path="settings/download-clients"
      data={data}
      error={error}
      empty={NEW_CLIENT}
      summary={(client) => `${client.host}:${client.port} · ${client.kind === 'sabnzbd' ? 'Category' : 'Label'} ${client.label}`}
      protocol={(client) => (client.kind === 'sabnzbd' ? 'usenet' : 'torrent')}
      managed={(client) =>
        client.managedBy === 'env'
          ? {
              badge: 'Environment',
              badgeTitle: `BOOKARR__DOWNLOADCLIENTS__${client.envKey}__*`,
              note: `Configured with BOOKARR__DOWNLOADCLIENTS__${client.envKey}__* variables.`,
            }
          : undefined
      }
      fields={(value, set) => {
        const usenet = value.kind === 'sabnzbd'
        return (
          <>
            <Field label="Type">
              <Select
                className="w-full"
                value={value.kind}
                onChange={(e) => {
                  const kind = e.target.value as DownloadClient['kind']
                  set({
                    kind,
                    port: value.port === DEFAULT_PORTS[value.kind] ? DEFAULT_PORTS[kind] : value.port,
                    // SABnzbd has no per-job directory, and its field is hidden.
                    ...(kind === 'sabnzbd' && { downloadDir: '' }),
                  })
                }}
              >
                <option value="transmission">Transmission</option>
                <option value="qbittorrent">qBittorrent</option>
                <option value="sabnzbd">SABnzbd</option>
              </Select>
            </Field>
            <Field label="Name">
              <TextInput required value={value.name} onChange={(e) => set({ name: e.target.value })} />
            </Field>
            <Field label="Host">
              <TextInput required placeholder="localhost" value={value.host} onChange={(e) => set({ host: e.target.value })} />
            </Field>
            <Field label="Port">
              <TextInput type="number" required min={1} max={65535} value={value.port} onChange={(e) => set({ port: Number(e.target.value) })} />
            </Field>
            <Field label="URL base" hint="Only when behind a reverse proxy sub-path.">
              <TextInput value={value.urlBase} onChange={(e) => set({ urlBase: e.target.value })} />
            </Field>
            <Checkbox className="sm:self-center" label="Use TLS (https)" checked={value.useTls} onChange={(e) => set({ useTls: e.target.checked })} />
            {usenet ? (
              <Field label="API key" hint="Found in SABnzbd under Config → General.">
                <TextInput type="password" required autoComplete="new-password" value={value.apiKey} onChange={(e) => set({ apiKey: e.target.value })} />
              </Field>
            ) : (
              <>
                <Field label="Username">
                  <TextInput autoComplete="off" value={value.username} onChange={(e) => set({ username: e.target.value })} />
                </Field>
                <Field label="Password">
                  <TextInput type="password" autoComplete="new-password" value={value.password} onChange={(e) => set({ password: e.target.value })} />
                </Field>
              </>
            )}
            <Field label={usenet ? 'Category' : 'Label'} hint={usenet ? 'SABnzbd category Bookarr uses; created if missing' : 'Applied to every download Bookarr sends'}>
              <TextInput placeholder="bookarr" value={value.label} onChange={(e) => set({ label: e.target.value })} />
            </Field>
            {!usenet && (
              <Field label="Download directory" hint="Empty uses the client's default.">
                <TextInput value={value.downloadDir} onChange={(e) => set({ downloadDir: e.target.value })} />
              </Field>
            )}
            <Field label="Remote path" hint="Path as the download client reports it.">
              <TextInput value={value.remotePath} onChange={(e) => set({ remotePath: e.target.value })} />
            </Field>
            <Field label="Local path" hint="The same folder as Bookarr sees it.">
              <TextInput value={value.localPath} onChange={(e) => set({ localPath: e.target.value })} />
            </Field>
            <Field label="Priority" hint="Lower is preferred.">
              <TextInput type="number" min={1} value={value.priority} onChange={(e) => set({ priority: Number(e.target.value) })} />
            </Field>
            <div className="space-y-2 sm:self-center">
              <Checkbox
                label="Remove on import"
                description={usenet ? 'Remove the job from SABnzbd history after import (SABnzbd keeps the files)' : undefined}
                checked={value.removeOnImport}
                onChange={(e) => set({ removeOnImport: e.target.checked })}
              />
              <Checkbox label="Enabled" checked={value.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
            </div>
          </>
        )
      }}
    />
  )
}
