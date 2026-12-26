import type { AcquisitionSettings } from '../../../api/types'
import { EnvHint } from '../../../components/admin/EnvHint'
import { SettingsForm } from '../../../components/admin/SettingsForm'
import { useSettings } from '../../../components/admin/useSettings'
import { TextInput, Toggle } from '../../../components/ui/form'
import { SettingsRow } from '../../../components/ui/settings'

const TOGGLES = [
  ['searchOnApprove', 'Search on approval', 'Search as soon as a request is approved.'],
  ['searchOnAdd', 'Search on add', 'Search as soon as a book is added to the library.'],
  ['retryFailed', 'Retry failed downloads', 'Search again after a download fails.'],
] as const

const NUMBERS = [
  ['missingSearchHours', 'Missing search interval (hours)', 1],
  ['queuePollSeconds', 'Queue poll interval (seconds)', 5],
  ['minSeeders', 'Minimum seeders', 0],
] as const

export function AcquisitionSettingsPage() {
  const settings = useSettings<AcquisitionSettings>('settings/acquisition')
  const { set, isEnvManaged, envVar } = settings
  return (
    <SettingsForm title="Acquisition" settings={settings}>
      {(value) => (
        <>
          {TOGGLES.map(([key, label, description]) => (
            <SettingsRow key={key} label={label} description={description}>
              <Toggle label={label} disabled={isEnvManaged(key)} checked={value[key]} onChange={(on) => set({ [key]: on })} />
              <EnvHint vars={[envVar(key)]} />
            </SettingsRow>
          ))}
          {NUMBERS.map(([key, label, min]) => (
            <SettingsRow key={key} label={label} htmlFor={key}>
              <TextInput id={key} type="number" required min={min} disabled={isEnvManaged(key)} value={value[key]} onChange={(e) => set({ [key]: Number(e.target.value) })} className="max-w-32" />
              <EnvHint vars={[envVar(key)]} />
            </SettingsRow>
          ))}
        </>
      )}
    </SettingsForm>
  )
}
