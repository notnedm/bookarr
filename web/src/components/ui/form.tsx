import { Switch } from '@headlessui/react'
import type { ComponentProps, ReactNode } from 'react'

const FIELD =
  'rounded-md border border-gray-600 bg-gray-700/60 px-3 py-2 text-sm text-gray-100 placeholder:text-gray-500 focus:border-indigo-500 focus:ring-1 focus:ring-indigo-500 focus:outline-none disabled:opacity-50'

export function TextInput({ className = '', type = 'text', ...props }: ComponentProps<'input'>) {
  return <input type={type} className={`w-full ${FIELD} ${className}`} {...props} />
}

export function Select({ className = '', ...props }: ComponentProps<'select'>) {
  return <select className={`${FIELD} bg-gray-800 ${className}`} {...props} />
}

interface CheckboxProps extends Omit<ComponentProps<'input'>, 'type'> {
  label: ReactNode
  description?: ReactNode
}

export function Checkbox({ label, description, className = '', disabled, ...props }: CheckboxProps) {
  return (
    <label className={`flex items-start gap-3 ${disabled ? 'opacity-60' : 'cursor-pointer'} ${className}`}>
      <input type="checkbox" disabled={disabled} className="mt-0.5 size-4 shrink-0 accent-indigo-500" {...props} />
      <span className="min-w-0 flex-1">
        <span className="block text-sm font-medium text-gray-100">{label}</span>
        {description && <span className="block text-xs text-gray-400">{description}</span>}
      </span>
    </label>
  )
}

interface ToggleProps {
  checked: boolean
  onChange: (checked: boolean) => void
  /** Accessible name. */
  label: string
  id?: string
  disabled?: boolean
}

export function Toggle({ checked, onChange, label, id, disabled }: ToggleProps) {
  return (
    <Switch
      id={id}
      checked={checked}
      onChange={onChange}
      disabled={disabled}
      aria-label={label}
      className="group inline-flex h-6 w-11 shrink-0 items-center rounded-full bg-gray-600 transition focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-400 data-checked:bg-indigo-600 data-disabled:opacity-50"
    >
      <span className="size-5 translate-x-0.5 rounded-full bg-white shadow transition group-data-checked:translate-x-5.5" />
    </Switch>
  )
}
