import type { ReactNode } from 'react'
import { NOTIFICATION_EVENTS, testNotification, type NotificationAgent, type NotificationSettings } from '../../../api/notifyHooks'
import { EnvHint } from '../../../components/admin/EnvHint'
import { Loadable } from '../../../components/admin/Loadable'
import { TagInput } from '../../../components/admin/TagInput'
import { useAction } from '../../../components/admin/useAction'
import { useSettings } from '../../../components/admin/useSettings'
import { Button } from '../../../components/ui/Button'
import { Checkbox, Select, TextInput, Toggle } from '../../../components/ui/form'
import { SettingsRow } from '../../../components/ui/settings'

type Settings = ReturnType<typeof useSettings<NotificationSettings>>
type KeysOf<T> = { [K in keyof NotificationSettings]: NotificationSettings[K] extends T ? K : never }[keyof NotificationSettings] & string

const PRIORITIES = ['Min', 'Low', 'Default', 'High', 'Max']

export function NotificationsSettingsPage() {
  const settings = useSettings<NotificationSettings>('settings/notifications')
  const { set, isEnvManaged, envVar } = settings
  const { busy, run } = useAction()
  return (
    <Loadable data={settings.value} error={settings.error}>
      {(value) => {
        const test = (agent: NotificationAgent) => ({
          loading: busy === agent,
          disabled: !!busy,
          onClick: () => void run(agent, () => testNotification(agent, value), 'Test notification sent', false),
        })

        const text = (key: KeysOf<string>, label: string, props: Partial<Parameters<typeof TextInput>[0]> = {}, description?: ReactNode) => (
          <SettingsRow label={label} htmlFor={key} description={description}>
            <TextInput id={key} disabled={isEnvManaged(key)} value={value[key]} onChange={(e) => set({ [key]: e.target.value })} {...props} />
            <EnvHint vars={[envVar(key)]} />
          </SettingsRow>
        )
        const toggle = (key: KeysOf<boolean>, label: string, description?: string) => (
          <SettingsRow label={label} description={description}>
            <Toggle label={label} disabled={isEnvManaged(key)} checked={value[key]} onChange={(on) => set({ [key]: on })} />
            <EnvHint vars={[envVar(key)]} />
          </SettingsRow>
        )
        const secret = { type: 'password', autoComplete: 'new-password' }

        return (
          <form onSubmit={settings.save} className="py-6">
            <h2 className="text-xl font-bold text-white">Notifications</h2>
            <p className="mt-1 text-sm text-gray-400">Send events outside Bookarr. In-app notifications are always on.</p>

            <AgentCard title="Email" description="Send mail through your SMTP server." test={test('email')}>
              {toggle('emailEnabled', 'Enable email')}
              <Events field="emailEvents" settings={settings} value={value} />
              {text('smtpHost', 'SMTP server', { placeholder: 'smtp.example.com', required: value.emailEnabled })}
              <SettingsRow label="Port" htmlFor="smtpPort">
                <TextInput id="smtpPort" type="number" min={1} max={65535} required disabled={isEnvManaged('smtpPort')} value={value.smtpPort} onChange={(e) => set({ smtpPort: Number(e.target.value) })} className="max-w-32" />
                <EnvHint vars={[envVar('smtpPort')]} />
              </SettingsRow>
              <SettingsRow label="Security" htmlFor="smtpSecurity">
                <Select id="smtpSecurity" disabled={isEnvManaged('smtpSecurity')} value={value.smtpSecurity} onChange={(e) => set({ smtpSecurity: e.target.value as NotificationSettings['smtpSecurity'] })}>
                  <option value="starttls">STARTTLS (usually port 587)</option>
                  <option value="tls">TLS (usually port 465)</option>
                  <option value="none">None (unencrypted)</option>
                </Select>
                <EnvHint vars={[envVar('smtpSecurity')]} />
              </SettingsRow>
              {text('smtpUsername', 'Username', { autoComplete: 'off' }, 'Leave empty if the server needs no sign-in.')}
              {text('smtpPassword', 'Password', secret, value.smtpSecurity === 'none' ? 'Sent unencrypted with the current security setting.' : undefined)}
              {text('emailFrom', 'From address', { type: 'email', placeholder: 'bookarr@example.com', required: value.emailEnabled })}
              {text('emailFromName', 'From name')}
              {toggle('emailToUsers', 'Email users', 'About their own requests, watchlist and Kindle copies.')}
              {toggle('emailToManagers', 'Email managers', 'About new requests and failed or blocked downloads.')}
              <SettingsRow label="Extra recipients" htmlFor="emailExtraRecipients" description="Also receive everything sent to managers.">
                <TagInput id="emailExtraRecipients" placeholder="name@example.com" disabled={isEnvManaged('emailExtraRecipients')} value={value.emailExtraRecipients} onChange={(emailExtraRecipients) => set({ emailExtraRecipients })} />
                <EnvHint vars={[envVar('emailExtraRecipients')]} />
              </SettingsRow>
            </AgentCard>

            <AgentCard title="Webhook" description="POST a JSON body to a URL." test={test('webhook')}>
              {toggle('webhookEnabled', 'Enable webhook')}
              <Events field="webhookEvents" settings={settings} value={value} />
              {text('webhookUrl', 'URL', { type: 'url', placeholder: 'https://example.com/hook', required: value.webhookEnabled })}
              {text('webhookAuthHeader', 'Authorization header', secret, 'Sent as is, e.g. “Bearer …”.')}
              <SettingsRow label="Body template" htmlFor="webhookTemplate" description={<>Optional Go template; empty sends the default JSON. Fields: <code>.Event .Title .Message .URL .Book .User .Timestamp</code>. Quote values with <code>{'{{json .Title}}'}</code>.</>}>
                <textarea
                  id="webhookTemplate"
                  rows={5}
                  spellCheck={false}
                  placeholder={'{"content": {{json .Title}}}'}
                  disabled={isEnvManaged('webhookTemplate')}
                  value={value.webhookTemplate}
                  onChange={(e) => set({ webhookTemplate: e.target.value })}
                  className="w-full rounded-md border border-gray-600 bg-gray-700/60 px-3 py-2 font-mono text-sm text-gray-100 placeholder:text-gray-500 focus:border-indigo-500 focus:ring-1 focus:ring-indigo-500 focus:outline-none disabled:opacity-50"
                />
                <EnvHint vars={[envVar('webhookTemplate')]} />
              </SettingsRow>
            </AgentCard>

            <AgentCard title="ntfy" description="Push notifications through ntfy.sh or your own ntfy server." test={test('ntfy')}>
              {toggle('ntfyEnabled', 'Enable ntfy')}
              <Events field="ntfyEvents" settings={settings} value={value} />
              {text('ntfyUrl', 'Server URL', { type: 'url', required: value.ntfyEnabled })}
              {text('ntfyTopic', 'Topic', { pattern: '[-_A-Za-z0-9]{1,64}', required: value.ntfyEnabled }, 'Anyone who knows the topic of a public server can read it.')}
              {text('ntfyToken', 'Access token', secret)}
              <SettingsRow label="Priority" htmlFor="ntfyPriority">
                <Select id="ntfyPriority" disabled={isEnvManaged('ntfyPriority')} value={value.ntfyPriority} onChange={(e) => set({ ntfyPriority: Number(e.target.value) })}>
                  {PRIORITIES.map((label, i) => (
                    <option key={label} value={i + 1}>
                      {label}
                    </option>
                  ))}
                </Select>
                <EnvHint vars={[envVar('ntfyPriority')]} />
              </SettingsRow>
            </AgentCard>

            <div className="sticky bottom-16 z-10 mt-6 flex justify-end gap-2 border-t border-gray-700 bg-gray-900/95 py-3 backdrop-blur lg:bottom-0">
              <Button type="submit" loading={settings.saving} disabled={!settings.dirty}>
                Save changes
              </Button>
            </div>
          </form>
        )
      }}
    </Loadable>
  )
}

interface AgentCardProps {
  title: string
  description: string
  test: { loading: boolean; disabled: boolean; onClick: () => void }
  children: ReactNode
}

function AgentCard({ title, description, test, children }: AgentCardProps) {
  return (
    <section aria-label={title} className="mt-6 rounded-lg bg-gray-800/40 p-4 ring-1 ring-gray-700 sm:p-6">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h3 className="text-lg font-semibold text-white">{title}</h3>
          <p className="mt-1 text-sm text-gray-400">{description}</p>
        </div>
        <Button variant="secondary" size="sm" {...test}>
          Test
        </Button>
      </div>
      <div className="mt-2 divide-y divide-gray-800">{children}</div>
    </section>
  )
}

function Events({ field, settings, value }: { field: KeysOf<string[]>; settings: Settings; value: NotificationSettings }) {
  const selected = value[field]
  return (
    <SettingsRow label="Events">
      <fieldset disabled={settings.isEnvManaged(field)} className="grid gap-2 sm:grid-cols-2">
        {NOTIFICATION_EVENTS.map(([event, label]) => (
          <Checkbox
            key={event}
            label={label}
            disabled={settings.isEnvManaged(field)}
            checked={selected.includes(event)}
            onChange={(e) => settings.set({ [field]: e.target.checked ? [...selected, event] : selected.filter((v) => v !== event) })}
          />
        ))}
      </fieldset>
      <EnvHint vars={[settings.envVar(field)]} />
    </SettingsRow>
  )
}
