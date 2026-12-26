import { createContext, useContext, useMemo, type ReactNode } from 'react'
import { Navigate, Outlet, useLocation } from 'react-router'
import useSWR from 'swr'
import { api, ApiError, errorMessage } from '../api/client'
import { hasPermission, type UserDTO } from '../api/types'
import { LiveProvider } from '../components/notifications/LiveProvider'
import { Button } from '../components/ui/Button'
import { EmptyState, Spinner } from '../components/ui/feedback'
import { useToast } from '../components/ui/Toast'

interface Auth {
  user: UserDTO
  can: (permission: number) => boolean
  logout: () => Promise<void>
}

const AuthContext = createContext<Auth | null>(null)

export function useAuth(): Auth {
  const auth = useContext(AuthContext)
  if (!auth) throw new Error('useAuth must be used inside AuthProvider')
  return auth
}

/** Gates its children behind a signed-in user; redirects to /login otherwise. */
export function AuthProvider({ children }: { children: ReactNode }) {
  const { data: user, error, mutate } = useSWR<UserDTO>('auth/me')
  const location = useLocation()
  const toast = useToast()

  const auth = useMemo<Auth | null>(
    () =>
      user
        ? {
            user,
            can: (permission) => hasPermission(user, permission),
            logout: async () => {
              try {
                await api.post('auth/logout')
              } catch (e) {
                toast.error(errorMessage(e))
                return
              }
              // Full reload drops every cached response of the signed-out user.
              // noredirect keeps SSO auto-redirect from signing straight back in.
              window.location.assign(new URL('login?noredirect', document.baseURI))
            },
          }
        : null,
    [user, toast],
  )

  if (error instanceof ApiError && error.status === 401) {
    const next = location.pathname + location.search
    return <Navigate to={next === '/' ? '/login' : `/login?next=${encodeURIComponent(next)}`} replace />
  }
  if (!auth) {
    return (
      <div className="flex min-h-screen items-center justify-center">
        {error ? (
          <EmptyState
            title="Can't reach the server"
            description={errorMessage(error)}
            action={<Button onClick={() => void mutate()}>Try again</Button>}
          />
        ) : (
          <Spinner className="size-10" />
        )}
      </div>
    )
  }
  return (
    <AuthContext.Provider value={auth}>
      <LiveProvider user={auth.user}>{children}</LiveProvider>
    </AuthContext.Provider>
  )
}

/** Layout route that only renders its children for users holding permission. */
export function RequirePermission({ permission }: { permission: number }) {
  const { can } = useAuth()
  return can(permission) ? <Outlet /> : <Navigate to="/" replace />
}
