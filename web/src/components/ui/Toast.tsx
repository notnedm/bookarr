import { CheckCircleIcon, ExclamationCircleIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'

interface Toast {
  id: number
  kind: 'success' | 'error'
  message: string
}

interface ToastApi {
  success: (message: string) => void
  error: (message: string) => void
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
    const push = (kind: Toast['kind'], message: string) => {
      const id = ++nextId.current
      setToasts((list) => [...list.slice(1 - MAX_TOASTS), { id, kind, message }])
      setTimeout(() => dismiss(id), kind === 'error' ? 8000 : 4000)
    }
    return { success: (m) => push('success', m), error: (m) => push('error', m) }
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
            <p className="min-w-0 flex-1 break-words text-gray-200">{toast.message}</p>
            <button type="button" onClick={() => dismiss(toast.id)} aria-label="Dismiss" className="text-gray-500 hover:text-gray-200">
              <XMarkIcon className="size-4" />
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}
