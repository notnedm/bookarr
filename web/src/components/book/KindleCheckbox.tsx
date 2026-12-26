import { Checkbox } from '../ui/form'

interface KindleCheckboxProps {
  checked: boolean
  onChange: (checked: boolean) => void
  /** Only ebooks can be converted, so this is off unless an ebook is being requested. */
  disabled: boolean
}

export function KindleCheckbox({ checked, onChange, disabled }: KindleCheckboxProps) {
  return (
    <Checkbox
      className="mt-4"
      label="Kindle compatible"
      description="Automatically create an AZW3 copy for Kindle USB when it arrives"
      disabled={disabled}
      checked={checked && !disabled}
      onChange={(e) => onChange(e.target.checked)}
    />
  )
}
