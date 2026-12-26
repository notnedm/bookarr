import type { ReactNode } from 'react'
import type { EnvManaged } from '../../api/types'
import { Button } from '../ui/Button'
import { SettingsSection } from '../ui/settings'
import { Loadable } from './Loadable'
import type { useSettings } from './useSettings'

interface SettingsFormProps<T extends EnvManaged> {
  title: string
  description?: string
  settings: ReturnType<typeof useSettings<T>>
  children: (value: T) => ReactNode
}

export function SettingsForm<T extends EnvManaged>({ title, description, settings, children }: SettingsFormProps<T>) {
  return (
    <Loadable data={settings.value} error={settings.error}>
      {(value) => (
        <form onSubmit={settings.save}>
          <SettingsSection
            title={title}
            description={description}
            actions={
              <Button type="submit" loading={settings.saving} disabled={!settings.dirty}>
                Save changes
              </Button>
            }
          >
            {children(value)}
          </SettingsSection>
        </form>
      )}
    </Loadable>
  )
}
