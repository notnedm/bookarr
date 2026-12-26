import { Fragment, useCallback, useEffect, useState, type FormEvent } from 'react'
import { Navigate, useNavigate, useSearchParams } from 'react-router'
import useSWR from 'swr'
import { api, ApiError, apiUrl, errorMessage } from '../api/client'
import { useStatus } from '../api/hooks'
import type { AuthMethod, UserDTO } from '../api/types'
import { AuthShell } from '../auth/AuthShell'
import { usePlexLogin } from '../auth/usePlexLogin'
import { Field } from '../components/admin/Field'
import { Button } from '../components/ui/Button'
import { Spinner } from '../components/ui/feedback'
import { TextInput } from '../components/ui/form'

/** Only same-app paths are honoured, so ?next= cannot redirect off-site. */
function safeNext(next: string | null): string {
  return next && next.startsWith('/') && !next.startsWith('//') && !next.includes('\\') ? next : '/'
}

function PlexLogin({ onSuccess }: { onSuccess: (user: UserDTO) => void }) {
  const { login, pending, error } = usePlexLogin(onSuccess)
  return (
    <div>
      <button
        type="button"
        onClick={() => void login()}
        disabled={pending}
        className="flex w-full items-center justify-center gap-2 rounded-md bg-[#e5a00d] px-4 py-3 font-semibold text-gray-900 transition hover:bg-[#f0ad1f] disabled:opacity-60"
      >
        {pending && <Spinner className="size-5" />}
        {pending ? 'Waiting for Plex…' : 'Sign in with Plex'}
      </button>
      {error && (
        <p role="alert" className="mt-4 text-sm text-red-400">
          {error}
        </p>
      )}
    </div>
  )
}

function loginError(error: unknown): string {
  if (error instanceof ApiError && error.status === 429) {
    if (!error.retryAfter) return 'Too many attempts — try again later'
    const minutes = Math.ceil(error.retryAfter / 60)
    return `Too many attempts — try again in ${minutes} minute${minutes === 1 ? '' : 's'}`
  }
  return errorMessage(error)
}

function LocalLogin({ primary, onSuccess }: { primary: boolean; onSuccess: (user: UserDTO) => void }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    setError(undefined)
    try {
      onSuccess(await api.post<UserDTO>('auth/local', { username, password }))
    } catch (e) {
      setError(loginError(e))
      setBusy(false)
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4 text-left text-sm">
      <Field label="Username">
        <TextInput name="username" autoComplete="username" autoCapitalize="none" autoFocus={primary} required value={username} onChange={(e) => setUsername(e.target.value)} />
      </Field>
      <Field label="Password">
        <TextInput name="password" type="password" autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      {error && (
        <p role="alert" className="text-red-400">
          {error}
        </p>
      )}
      <Button type="submit" variant={primary ? 'primary' : 'secondary'} size="lg" className="w-full" loading={busy}>
        Sign in
      </Button>
    </form>
  )
}

export function LoginPage() {
  const [params] = useSearchParams()
  const next = safeNext(params.get('next'))
  const redirectError = params.get('error')
  const navigate = useNavigate()
  const status = useStatus()
  const me = useSWR<UserDTO>('auth/me', { shouldRetryOnError: false })
  const { mutate } = me

  const onSuccess = useCallback(
    async (user: UserDTO) => {
      await mutate(user, { revalidate: false })
      navigate(next, { replace: true })
    },
    [mutate, navigate, next],
  )

  const auth = status.data?.auth
  const signedIn = !!me.data && !me.error
  const oidcUrl = apiUrl(`auth/oidc/login?next=${encodeURIComponent(next)}`)
  // Waits for auth/me so a signed-in user goes straight to next instead of the provider.
  const autoRedirect = auth?.method === 'oidc' && auth.oidcAutoRedirect && !!me.error && redirectError === null && !params.has('noredirect')

  useEffect(() => {
    // replace: Back from the provider must not land on a page that redirects again.
    if (autoRedirect) window.location.replace(oidcUrl)
  }, [autoRedirect, oidcUrl])

  if (signedIn) return <Navigate to={next} replace />

  function option(method: AuthMethod, primary: boolean) {
    switch (method) {
      case 'plex':
        return <PlexLogin onSuccess={onSuccess} />
      case 'local':
        return <LocalLogin primary={primary} onSuccess={onSuccess} />
      case 'oidc':
        return (
          <Button variant={primary ? 'primary' : 'secondary'} size="lg" className="w-full" onClick={() => window.location.assign(oidcUrl)}>
            Sign in with {auth?.oidcProviderName}
          </Button>
        )
    }
  }

  function content() {
    if (!status.data || !auth) {
      return status.error ? (
        <div className="mt-6 space-y-4">
          <p role="alert" className="text-sm text-red-400">
            {errorMessage(status.error)}
          </p>
          <Button onClick={() => void status.mutate()}>Try again</Button>
        </div>
      ) : (
        <Spinner className="mx-auto mt-6 size-8" />
      )
    }
    if (autoRedirect) {
      return (
        <div className="mt-6 flex items-center justify-center gap-3 text-sm text-gray-300">
          <Spinner className="size-5" />
          Redirecting to {auth.oidcProviderName}…
        </div>
      )
    }
    const methods = [auth.method, ...auth.methods.filter((m) => m !== auth.method)]
    return (
      <>
        <p className="mt-6 text-sm text-gray-300">
          {!status.data.initialized && auth.method !== 'local'
            ? 'Sign in to become the administrator — the first account to sign in owns Bookarr.'
            : 'Sign in to request and download books'}
        </p>
        {redirectError && (
          <p role="alert" className="mt-4 rounded-md border border-red-500 bg-red-600/20 px-3 py-2 text-sm break-words text-red-200">
            {redirectError}
          </p>
        )}
        <div className="mt-6 space-y-4">
          {methods.map((method, i) => (
            <Fragment key={method}>
              {i > 0 && (
                <div className="flex items-center gap-3 text-xs text-gray-500 uppercase before:h-px before:flex-1 before:bg-gray-700 after:h-px after:flex-1 after:bg-gray-700">
                  or
                </div>
              )}
              {option(method, i === 0)}
            </Fragment>
          ))}
        </div>
      </>
    )
  }

  return <AuthShell>{content()}</AuthShell>
}
