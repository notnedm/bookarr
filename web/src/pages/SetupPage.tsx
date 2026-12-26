import { useState, type FormEvent } from 'react'
import { Navigate, useNavigate } from 'react-router'
import useSWR, { useSWRConfig } from 'swr'
import { api, ApiError, errorMessage } from '../api/client'
import { useStatus } from '../api/hooks'
import type { StatusResponse, UserDTO } from '../api/types'
import { AuthShell } from '../auth/AuthShell'
import { isValidNewPassword, NewPasswordFields } from '../auth/NewPasswordFields'
import { Field } from '../components/admin/Field'
import { Button } from '../components/ui/Button'
import { Spinner } from '../components/ui/feedback'
import { TextInput } from '../components/ui/form'
import { useToast } from '../components/ui/Toast'

/** Onboarding: creates the owner account while no users exist. */
export function SetupPage() {
  const status = useStatus()
  const me = useSWR<UserDTO>('auth/me', { shouldRetryOnError: false })
  const { mutate } = useSWRConfig()
  const navigate = useNavigate()
  const toast = useToast()
  const [username, setUsername] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()

  if (status.data && !status.data.auth.setupRequired) return <Navigate to={me.data ? '/' : '/login'} replace />

  // Clears setupRequired at once so the app stops redirecting here, then revalidates.
  const finishSetup = () =>
    mutate<StatusResponse>('status', (s) => s && { ...s, initialized: true, auth: { ...s.auth, setupRequired: false } })

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    setError(undefined)
    try {
      const user = await api.post<UserDTO>('auth/setup', { username: username.trim(), email: email.trim() || undefined, password })
      await me.mutate(user, { revalidate: true })
      await finishSetup()
      toast.success('Welcome to Bookarr')
      navigate('/', { replace: true })
    } catch (e) {
      setBusy(false)
      if (e instanceof ApiError && e.status === 409) {
        toast.error('An administrator already exists')
        await finishSetup()
        navigate('/login', { replace: true })
        return
      }
      setError(errorMessage(e))
      // 403: setup is closed or local sign-in is disabled; the status decides where to go.
      if (e instanceof ApiError && e.status === 403) await status.mutate()
    }
  }

  return (
    <AuthShell>
      {status.data ? (
        <>
          <h1 className="mt-6 text-xl font-bold text-white">Create the administrator account</h1>
          <p className="mt-2 text-sm text-gray-300">This account owns Bookarr and can manage settings, users and requests.</p>
          <form onSubmit={submit} className="mt-6 space-y-4 text-left text-sm">
            <Field label="Username">
              <TextInput autoComplete="username" autoCapitalize="none" autoFocus required value={username} onChange={(e) => setUsername(e.target.value)} />
            </Field>
            <Field label="Email (optional)">
              <TextInput type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
            </Field>
            <NewPasswordFields password={password} confirm={confirm} onPasswordChange={setPassword} onConfirmChange={setConfirm} />
            {error && (
              <p role="alert" className="text-red-400">
                {error}
              </p>
            )}
            <Button type="submit" size="lg" className="w-full" loading={busy} disabled={!username.trim() || !isValidNewPassword(password, confirm)}>
              Create account
            </Button>
          </form>
        </>
      ) : status.error ? (
        <div className="mt-6 space-y-4">
          <p role="alert" className="text-sm text-red-400">
            {errorMessage(status.error)}
          </p>
          <Button onClick={() => void status.mutate()}>Try again</Button>
        </div>
      ) : (
        <Spinner className="mx-auto mt-6 size-8" />
      )}
    </AuthShell>
  )
}
