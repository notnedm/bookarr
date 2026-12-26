import { CheckCircleIcon, ExclamationCircleIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'

interface Toast {
  id: number
  kind: 'success' | 'error'
  title?: string
  message?: string
  /** A button, or a download link when href is set. */
  action?: { label: string; onClick?: () => void; href?: string }
}

interface ToastApi {
  success: (message: string) => void
  error: (message: string) => void
  /** A titled toast with an optional action; stays longer. */
  notify: (toast: Omit<Toast, 'id'>) => void
}

const ToastContext = createContext<ToastApi | null>(null)

export function useToast(): ToastApi {
  const toast = useContext(ToastContext)
  if (!toast) throw new Error('useToast must be used inside ToastProvider')
  return toast
}

const MAX_TOASTS = 4

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const nextId = useRef(0)
  const dismiss = useCallback((id: number) => setToasts((list) => list.filter((t) => t.id !== id)), [])

  const toastApi = useMemo<ToastApi>(() => {
    const push = (toast: Omit<Toast, 'id'>) => {
      const id = ++nextId.current
      setToasts((list) => [...list.slice(1 - MAX_TOASTS), { id, ...toast }])
      setTimeout(() => dismiss(id), toast.title || toast.kind === 'error' ? 8000 : 4000)
    }
    return { success: (message) => push({ kind: 'success', message }), error: (message) => push({ kind: 'error', message }), notify: push }
  }, [dismiss])

  return (
    <ToastContext.Provider value={toastApi}>
      {children}
      <div aria-live="polite" className="pointer-events-none fixed top-4 right-4 z-[100] flex w-[min(22rem,calc(100vw-2rem))] flex-col gap-2">
        {toasts.map((toast) => (
          <div key={toast.id} className="pointer-events-auto flex items-start gap-3 rounded-lg bg-gray-800 p-4 text-sm shadow-2xl ring-1 ring-gray-600">
            {toast.kind === 'success' ? (
              <CheckCircleIcon className="size-5 shrink-0 text-green-400" />
            ) : (
              <ExclamationCircleIcon className="size-5 shrink-0 text-red-400" />
            )}
            <div className="min-w-0 flex-1 break-words text-gray-200">
              {toast.title && <p className="font-semibold text-white">{toast.title}</p>}
              {toast.message && <p>{toast.message}</p>}
              {toast.action &&
                (toast.action.href ? (
                  <a href={toast.action.href} download onClick={() => dismiss(toast.id)} className="mt-1 inline-block font-medium text-indigo-400 hover:underline">
                    {toast.action.label}
                  </a>
                ) : (
                  <button
                    type="button"
                    onClick={() => {
                      dismiss(toast.id)
                      toast.action?.onClick?.()
                    }}
                    className="mt-1 font-medium text-indigo-400 hover:underline"
                  >
                    {toast.action.label}
                  </button>
                ))}
            </div>
            <button type="button" onClick={() => dismiss(toast.id)} aria-label="Dismiss" className="text-gray-500 hover:text-gray-200">
              <XMarkIcon className="size-4" />
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}
