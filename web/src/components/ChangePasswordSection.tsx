import { useState, type FormEvent } from 'react'
import { api, errorMessage } from '../api/client'
import { isValidNewPassword, NewPasswordFields } from '../auth/NewPasswordFields'
import { Field } from './admin/Field'
import { Button } from './ui/Button'
import { TextInput } from './ui/form'
import { useToast } from './ui/Toast'

/** Password change for the signed-in local user. */
export function ChangePasswordSection() {
  const toast = useToast()
  const [current, setCurrent] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    setError(undefined)
    try {
      await api.post('auth/me/password', { currentPassword: current, newPassword: password })
      setCurrent('')
      setPassword('')
      setConfirm('')
      toast.success('Password changed')
    } catch (e) {
      setError(errorMessage(e))
    }
    setBusy(false)
  }

  return (
    <section className="mb-8 rounded-xl bg-gray-800 p-6 ring-1 ring-gray-700">
      <h2 className="text-xl font-bold text-white">Change password</h2>
      <p className="mt-1 text-sm text-gray-400">Changing your password signs out your other sessions.</p>
      <form onSubmit={submit} className="mt-4 max-w-sm space-y-4 text-sm">
        <Field label="Current password">
          <TextInput type="password" autoComplete="current-password" required value={current} onChange={(e) => setCurrent(e.target.value)} />
        </Field>
        <NewPasswordFields label="New password" password={password} confirm={confirm} onPasswordChange={setPassword} onConfirmChange={setConfirm} />
        {error && (
          <p role="alert" className="text-red-400">
            {error}
          </p>
        )}
        <Button type="submit" loading={busy} disabled={!current || !isValidNewPassword(password, confirm)}>
          Change password
        </Button>
      </form>
    </section>
  )
}
