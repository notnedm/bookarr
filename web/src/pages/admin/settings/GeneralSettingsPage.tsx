import { ArrowPathIcon, ClipboardIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { api } from '../../../api/client'
import { Permission, type GeneralSettings } from '../../../api/types'
import { useAuth } from '../../../auth/AuthProvider'
import { EnvHint } from '../../../components/admin/EnvHint'
import { LanguagePicker } from '../../../components/admin/LanguagePicker'
import { PermissionFields } from '../../../components/admin/permissions'
import { SettingsForm } from '../../../components/admin/SettingsForm'
import { useAction } from '../../../components/admin/useAction'
import { useSettings } from '../../../components/admin/useSettings'
import { Button } from '../../../components/ui/Button'
import { TextInput, Toggle } from '../../../components/ui/form'
import { ConfirmDialog } from '../../../components/ui/Modal'
import { SettingsRow } from '../../../components/ui/settings'
import { useToast } from '../../../components/ui/Toast'

export function GeneralSettingsPage() {
  const settings = useSettings<GeneralSettings>('settings/general')
  const { set, isEnvManaged, envVar } = settings
  const isAdmin = useAuth().can(Permission.Admin)
  return (
    <SettingsForm title="General" settings={settings}>
      {(value) => (
        <>
          <SettingsRow label="Application title" htmlFor="appTitle">
            <TextInput id="appTitle" required disabled={isEnvManaged('appTitle')} value={value.appTitle} onChange={(e) => set({ appTitle: e.target.value })} />
            <EnvHint vars={[envVar('appTitle')]} />
          </SettingsRow>
          <SettingsRow label="Application URL" description="External address of Bookarr (for reverse proxies and links)." htmlFor="applicationUrl">
            <TextInput id="applicationUrl" type="url" placeholder="https://books.example.com" disabled={isEnvManaged('applicationUrl')} value={value.applicationUrl} onChange={(e) => set({ applicationUrl: e.target.value })} />
            <EnvHint vars={[envVar('applicationUrl')]} />
          </SettingsRow>
          <SettingsRow label="Languages" description="Search results and releases are limited to these. Select at least one; the search page can still look in all languages.">
            <fieldset disabled={isEnvManaged('languages')} className="disabled:opacity-60">
              <LanguagePicker value={value.languages ?? []} onChange={(languages) => set({ languages })} />
            </fieldset>
            <EnvHint vars={[envVar('languages')]} />
          </SettingsRow>
          <SettingsRow label="Default permissions" description="Given to newly created users.">
            <fieldset disabled={isEnvManaged('defaultPermissions')} className="disabled:opacity-60">
              <PermissionFields value={value.defaultPermissions} onChange={(defaultPermissions) => set({ defaultPermissions })} />
            </fieldset>
            <EnvHint vars={[envVar('defaultPermissions')]} />
          </SettingsRow>
          <SettingsRow label="New Plex user access" description="Let anyone with access to your Plex server sign in.">
            <Toggle label="New Plex user access" disabled={isEnvManaged('newPlexUserAccess')} checked={value.newPlexUserAccess} onChange={(newPlexUserAccess) => set({ newPlexUserAccess })} />
            <EnvHint vars={[envVar('newPlexUserAccess')]} />
          </SettingsRow>
          {isAdmin && (
            <SettingsRow label="API key" description="Send as the X-Api-Key header for automation.">
              <ApiKey value={value.apiKey ?? ''} envManaged={!!value.apiKeyEnvManaged} />
              <EnvHint vars={[value.apiKeyEnvManaged ? 'BOOKARR__AUTH__APIKEY' : undefined]} />
            </SettingsRow>
          )}
        </>
      )}
    </SettingsForm>
  )
}

function ApiKey({ value, envManaged }: { value: string; envManaged: boolean }) {
  const toast = useToast()
  const { busy, run } = useAction()
  const [confirm, setConfirm] = useState(false)
  // Shown until the settings query (or an unsaved edit of it) carries the new key.
  const [regenerated, setRegenerated] = useState<string>()
  const key = regenerated ?? value

  async function copy() {
    try {
      await navigator.clipboard.writeText(key)
      toast.success('API key copied')
    } catch {
      toast.error('Copy failed. Select the key and copy it manually.')
    }
  }

  async function regenerate() {
    await run('regenerate', async () => setRegenerated((await api.post<{ apiKey: string }>('settings/general/regenerate-api-key')).apiKey), 'API key regenerated')
    setConfirm(false)
  }

  return (
    <div className="flex flex-wrap gap-2">
      <TextInput readOnly aria-label="API key" value={key} onFocus={(e) => e.target.select()} className="min-w-48 flex-1 font-mono" />
      <Button variant="secondary" onClick={() => void copy()}>
        <ClipboardIcon />
        Copy
      </Button>
      {!envManaged && (
        <Button variant="secondary" onClick={() => setConfirm(true)}>
          <ArrowPathIcon />
          Regenerate
        </Button>
      )}
      <ConfirmDialog
        open={confirm}
        title="Regenerate API key"
        message="Anything using the current key stops working."
        confirmLabel="Regenerate"
        loading={!!busy}
        onClose={() => setConfirm(false)}
        onConfirm={() => void regenerate()}
      />
    </div>
  )
}
