import { Field } from '../components/admin/Field'
import { TextInput } from '../components/ui/form'

const MIN_LENGTH = 8
const MAX_LENGTH = 256

export const isValidNewPassword = (password: string, confirm: string) => password.length >= MIN_LENGTH && password === confirm

function strength(password: string): [string, string] {
  if (password.length < MIN_LENGTH) return [`At least ${MIN_LENGTH} characters`, password ? 'text-red-400' : 'text-gray-400']
  const classes = [/[a-z]/, /[A-Z]/, /\d/, /[^a-zA-Z\d]/].filter((re) => re.test(password)).length
  if (password.length >= 16 || (password.length >= 12 && classes >= 3)) return ['Strength: strong', 'text-green-400']
  if (password.length >= 12 || classes >= 3) return ['Strength: good', 'text-indigo-300']
  return ['Strength: weak. Longer is stronger.', 'text-yellow-300']
}

interface NewPasswordFieldsProps {
  label?: string
  password: string
  confirm: string
  onPasswordChange: (password: string) => void
  onConfirmChange: (confirm: string) => void
}

/** New password with a strength hint, plus its confirmation. */
export function NewPasswordFields({ label = 'Password', password, confirm, onPasswordChange, onConfirmChange }: NewPasswordFieldsProps) {
  const [hint, color] = strength(password)
  const mismatch = confirm !== '' && confirm !== password
  return (
    <>
      <Field label={label} hint={<span className={color}>{hint}</span>}>
        <TextInput
          type="password"
          autoComplete="new-password"
          required
          minLength={MIN_LENGTH}
          maxLength={MAX_LENGTH}
          value={password}
          onChange={(e) => onPasswordChange(e.target.value)}
        />
      </Field>
      <Field label={`Confirm ${label.toLowerCase()}`} hint={mismatch && <span className="text-red-400">Passwords do not match</span>}>
        <TextInput
          type="password"
          autoComplete="new-password"
          required
          maxLength={MAX_LENGTH}
          aria-invalid={mismatch}
          value={confirm}
          onChange={(e) => onConfirmChange(e.target.value)}
        />
      </Field>
    </>
  )
}
