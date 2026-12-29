import { ArrowPathIcon, ClipboardIcon, EyeIcon, EyeSlashIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { api, errorMessage } from '../../../api/client'
import { Permission, type GeneralSettings } from '../../../api/types'
import { useAuth } from '../../../auth/AuthProvider'
import { EnvHint } from '../../../components/admin/EnvHint'
import { LanguagePicker } from '../../../components/admin/LanguagePicker'
import { PermissionFields } from '../../../components/admin/permissions'
import { SettingsForm } from '../../../components/admin/SettingsForm'
import { HiddenList } from '../../../components/book/HideMenu'
import { useAction } from '../../../components/admin/useAction'
import { useSettings } from '../../../components/admin/useSettings'
import { Button } from '../../../components/ui/Button'
import { TextInput, Toggle } from '../../../components/ui/form'
import { ConfirmDialog } from '../../../components/ui/Modal'
import { SettingsRow, SettingsSection } from '../../../components/ui/settings'
import { useToast } from '../../../components/ui/Toast'
import { copyText } from '../../../lib/copyText'

export function GeneralSettingsPage() {
  const settings = useSettings<GeneralSettings>('settings/general')
  const { set, isEnvManaged, envVar } = settings
  const isAdmin = useAuth().can(Permission.Admin)
  return (
    <>
    <SettingsForm title="General" settings={settings}>
      {(value) => (
        <>
          <SettingsRow label="Application title" htmlFor="appTitle">
            <TextInput id="appTitle" required disabled={isEnvManaged('appTitle')} value={value.appTitle} onChange={(e) => set({ appTitle: e.target.value })} />
            <EnvHint vars={[envVar('appTitle')]} />
          </SettingsRow>
          <SettingsRow label="Application URL" description="External address of Bookarr, used for links, sign-in and Kobo sync." htmlFor="applicationUrl">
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
          <SettingsRow label="Hide sensitive content on Discover" description="Keeps books about hate symbols and the like off the Discover home page. Search and section pages still show them.">
            <Toggle label="Hide sensitive content on Discover" disabled={isEnvManaged('hideSensitive')} checked={value.hideSensitive} onChange={(hideSensitive) => set({ hideSensitive })} />
            <EnvHint vars={[envVar('hideSensitive')]} />
          </SettingsRow>
          {isAdmin && (
            <SettingsRow label="API key" description="Send as the X-Api-Key header for automation.">
              <ApiKey envManaged={!!value.apiKeyEnvManaged} />
              <EnvHint vars={[value.apiKeyEnvManaged ? 'BOOKARR__AUTH__APIKEY' : undefined]} />
            </SettingsRow>
          )}
        </>
      )}
    </SettingsForm>
    <SettingsSection title="Hidden for everyone" description="Books hidden from Discover for all users, and books marked sensitive or not sensitive.">
      <div className="pt-2">
        <HiddenList everyone />
      </div>
    </SettingsSection>
    </>
  )
}

const fetchApiKey = async () => (await api.get<{ apiKey: string }>('settings/general/api-key')).apiKey

/** The key is only fetched to be shown or copied, and never cached. */
function ApiKey({ envManaged }: { envManaged: boolean }) {
  const toast = useToast()
  const { busy, run } = useAction()
  const [confirm, setConfirm] = useState(false)
  /** Set while revealed. */
  const [key, setKey] = useState<string>()
  const revealed = key !== undefined

  const reveal = () => run('reveal', async () => setKey(await fetchApiKey()), undefined, false)

  async function copy() {
    let value = key
    try {
      value ??= await fetchApiKey()
      await copyText(value)
      toast.success('API key copied')
    } catch (e) {
      if (value === undefined) return toast.error(errorMessage(e))
      // Show the key so it can be selected.
      setKey(value)
      toast.error('Copy failed. Select the key and copy it manually.')
    }
  }

  async function regenerate() {
    await run(
      'regenerate',
      async () => {
        const next = (await api.post<{ apiKey: string }>('settings/general/regenerate-api-key')).apiKey
        if (revealed) setKey(next)
      },
      'API key regenerated',
    )
    setConfirm(false)
  }

  return (
    <div className="flex flex-wrap gap-2">
      <TextInput readOnly aria-label="API key" value={key ?? '••••••••'} onFocus={(e) => e.target.select()} className="min-w-48 flex-1 font-mono" />
      <Button variant="secondary" loading={busy === 'reveal'} onClick={() => (revealed ? setKey(undefined) : void reveal())}>
        {revealed ? <EyeSlashIcon /> : <EyeIcon />}
        {revealed ? 'Hide' : 'Reveal'}
      </Button>
      <Button variant="secondary" onClick={() => void copy()}>
        <ClipboardIcon />
        Copy
      </Button>
      <Button variant="secondary" disabled={envManaged} onClick={() => setConfirm(true)}>
        <ArrowPathIcon />
        Regenerate
      </Button>
      <ConfirmDialog
        open={confirm}
        title="Regenerate API key"
        message="Anything using the current key stops working."
        confirmLabel="Regenerate"
        loading={busy === 'regenerate'}
        onClose={() => setConfirm(false)}
        onConfirm={() => void regenerate()}
      />
    </div>
  )
}
