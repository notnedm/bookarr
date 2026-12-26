import type { ReactNode } from 'react'

interface SettingsSectionProps {
  title: string
  description?: ReactNode
  children: ReactNode
  /** Sticky action bar, typically the save button. */
  actions?: ReactNode
}

export function SettingsSection({ title, description, children, actions }: SettingsSectionProps) {
  return (
    <section className="py-6">
      <h2 className="text-xl font-bold text-white">{title}</h2>
      {description && <p className="mt-1 text-sm text-gray-400">{description}</p>}
      <div className="mt-4 divide-y divide-gray-800">{children}</div>
      {actions && (
        <div className="sticky bottom-16 z-10 flex justify-end gap-2 border-t border-gray-700 bg-gray-900/95 py-3 backdrop-blur lg:bottom-0">
          {actions}
        </div>
      )}
    </section>
  )
}

interface SettingsRowProps {
  label: ReactNode
  description?: ReactNode
  /** id of the control, to associate the label with it. */
  htmlFor?: string
  children: ReactNode
}

export function SettingsRow({ label, description, htmlFor, children }: SettingsRowProps) {
  return (
    <div className="grid gap-2 py-4 sm:grid-cols-3 sm:gap-6">
      <div>
        <label htmlFor={htmlFor} className="text-sm font-semibold text-gray-300">
          {label}
        </label>
        {description && <p className="mt-1 text-xs text-gray-500">{description}</p>}
      </div>
      <div className="max-w-xl sm:col-span-2">{children}</div>
    </div>
  )
}
