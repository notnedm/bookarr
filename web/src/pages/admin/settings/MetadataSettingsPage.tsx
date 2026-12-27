import { api } from '../../../api/client'
import type { MetadataSettings } from '../../../api/types'
import { EnvHint } from '../../../components/admin/EnvHint'
import { SettingsForm } from '../../../components/admin/SettingsForm'
import { useAction } from '../../../components/admin/useAction'
import { useSettings } from '../../../components/admin/useSettings'
import { Button } from '../../../components/ui/Button'
import { Select, TextInput, Toggle } from '../../../components/ui/form'
import { SettingsRow } from '../../../components/ui/settings'

const PROVIDERS = [
  { id: 'openlibrary', label: 'Open Library', toggle: 'enableOpenLibrary', key: undefined, description: 'Free catalogue, the primary identity of books.' },
  { id: 'googlebooks', label: 'Google Books', toggle: 'enableGoogleBooks', key: 'googleBooksApiKey', description: 'API key is optional.' },
  { id: 'hardcover', label: 'Hardcover', toggle: 'enableHardcover', key: 'hardcoverApiKey', description: 'Requires an API key.' },
  { id: 'audible', label: 'Audible', toggle: 'enableAudible', key: undefined, description: 'Audiobook narrators, duration and covers.' },
  { id: 'goodreads', label: 'Goodreads', toggle: 'enableGoodreads', key: 'goodreadsApiKey', description: "Fallback for series and genres. Uses Goodreads' retired API, which can stop working at any time." },
] as const

const REGIONS = ['us', 'uk', 'ca', 'au', 'de', 'fr', 'it', 'es', 'in', 'jp']

export function MetadataSettingsPage() {
  const settings = useSettings<MetadataSettings>('settings/metadata')
  const { set, isEnvManaged, envVar } = settings
  const { busy, run } = useAction()
  return (
    <SettingsForm title="Metadata" description="Tests use the saved settings." settings={settings}>
      {(value) => (
        <>
          {PROVIDERS.map(({ id, label, toggle, key, description }) => (
            <SettingsRow key={id} label={label} description={description}>
              <div className="flex flex-wrap items-center gap-3">
                <Toggle label={`Enable ${label}`} disabled={isEnvManaged(toggle)} checked={value[toggle]} onChange={(on) => set({ [toggle]: on })} />
                {key && (
                  <TextInput
                    type="password"
                    autoComplete="new-password"
                    aria-label={`${label} API key`}
                    placeholder="API key"
                    disabled={isEnvManaged(key)}
                    value={value[key]}
                    onChange={(e) => set({ [key]: e.target.value })}
                    className="min-w-40 flex-1"
                  />
                )}
                <Button
                  variant="secondary"
                  size="sm"
                  loading={busy === id}
                  disabled={!!busy || settings.dirty}
                  onClick={() => void run(id, () => api.post('settings/metadata/test', { provider: id }), `${label} works`, false)}
                >
                  Test
                </Button>
              </div>
              <EnvHint vars={[envVar(toggle), key && envVar(key)]} />
            </SettingsRow>
          ))}
          <SettingsRow label="Audible region" htmlFor="audibleRegion">
            <Select id="audibleRegion" disabled={isEnvManaged('audibleRegion')} value={value.audibleRegion} onChange={(e) => set({ audibleRegion: e.target.value })}>
              {REGIONS.map((region) => (
                <option key={region} value={region}>
                  {region.toUpperCase()}
                </option>
              ))}
            </Select>
            <EnvHint vars={[envVar('audibleRegion')]} />
          </SettingsRow>
        </>
      )}
    </SettingsForm>
  )
}
