import { CheckCircleIcon, ExclamationCircleIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'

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

/** Toasts in the collapsed stack; older ones wait, their timers not running. */
const VISIBLE = 3
/** Bounds the queue; the oldest is dropped beyond it. */
const MAX_QUEUED = 20
/** How far each older toast peeks out behind the one in front. */
const PEEK = 10
const GAP = 8

export function ToastProvider({ children }: { children: ReactNode }) {
  /** Newest first. */
  const [toasts, setToasts] = useState<Toast[]>([])
  const [heights, setHeights] = useState<Record<number, number>>({})
  const [hovered, setHovered] = useState(false)
  const [focused, setFocused] = useState(false)
  const nextId = useRef(0)
  const list = useRef<HTMLOListElement>(null)
  const dismiss = useCallback((id: number) => setToasts((all) => all.filter((t) => t.id !== id)), [])
  const measure = useCallback((id: number, height: number) => setHeights((all) => (all[id] === height ? all : { ...all, [id]: height })), [])

  const toastApi = useMemo<ToastApi>(() => {
    const push = (toast: Omit<Toast, 'id'>) => {
      const id = ++nextId.current
      setToasts((all) => [{ id, ...toast }, ...all.slice(0, MAX_QUEUED - 1)])
    }
    return { success: (message) => push({ kind: 'success', message }), error: (message) => push({ kind: 'error', message }), notify: push }
  }, [])

  // Removing the hovered or focused toast does not reliably fire leave or blur.
  useEffect(() => {
    if (!list.current?.contains(document.activeElement)) setFocused(false)
    if (toasts.length === 0) {
      setHovered(false)
      setHeights({})
    }
  }, [toasts])

  const expanded = hovered || focused
  const front = toasts.length > 0 ? (heights[toasts[0].id] ?? 0) : 0
  let below = 0
  const offsets = toasts.map((toast, index) => {
    if (!expanded) return Math.min(index, VISIBLE - 1) * PEEK
    const offset = below
    below += (heights[toast.id] ?? 0) + GAP
    return offset
  })
  const height = expanded ? Math.max(0, below - GAP) : front + Math.max(0, Math.min(toasts.length, VISIBLE) - 1) * PEEK

  return (
    <ToastContext.Provider value={toastApi}>
      {children}
      <div
        aria-live="polite"
        className="pointer-events-none fixed top-14 right-0 z-[100] max-h-[calc(100dvh-3.5rem)] w-[min(24rem,100vw)] overflow-x-hidden overflow-y-auto p-4"
      >
        <ol
          ref={list}
          aria-label="Notifications"
          className={`relative ${toasts.length > 0 ? 'pointer-events-auto' : ''}`}
          style={{ height }}
          // Touch has no hover: tapping a toast focuses it, which expands the stack.
          onPointerEnter={(event) => event.pointerType === 'mouse' && setHovered(true)}
          onPointerLeave={(event) => event.pointerType === 'mouse' && setHovered(false)}
          onFocus={() => setFocused(true)}
          onBlur={(event) => !event.currentTarget.contains(event.relatedTarget) && setFocused(false)}
        >
          {toasts.map((toast, index) => (
            <ToastItem
              key={toast.id}
              toast={toast}
              index={index}
              count={toasts.length}
              expanded={expanded}
              offset={offsets[index]}
              frontHeight={front}
              onMeasure={measure}
              onDismiss={dismiss}
            />
          ))}
        </ol>
      </div>
    </ToastContext.Provider>
  )
}

interface ToastItemProps {
  toast: Toast
  /** 0 = newest, in front. */
  index: number
  count: number
  expanded: boolean
  offset: number
  frontHeight: number
  onMeasure: (id: number, height: number) => void
  onDismiss: (id: number) => void
}

function ToastItem({ toast, index, count, expanded, offset, frontHeight, onMeasure, onDismiss }: ToastItemProps) {
  const { id } = toast
  const content = useRef<HTMLDivElement>(null)
  const remaining = useRef(toast.title || toast.kind === 'error' ? 8000 : 4000)
  const paused = expanded || index >= VISIBLE
  const behind = !expanded && index > 0

  useEffect(() => {
    if (paused) return
    const started = Date.now()
    const timer = setTimeout(() => onDismiss(id), remaining.current)
    return () => {
      clearTimeout(timer)
      remaining.current -= Date.now() - started
    }
  }, [paused, id, onDismiss])

  useLayoutEffect(() => {
    const element = content.current
    if (!element) return
    const report = () => onMeasure(id, element.offsetHeight)
    report()
    const observer = new ResizeObserver(report)
    observer.observe(element)
    return () => observer.disconnect()
  }, [id, onMeasure])

  return (
    <li
      tabIndex={0}
      inert={behind}
      className={`absolute inset-x-0 top-0 origin-bottom overflow-hidden rounded-lg bg-gray-800 shadow-2xl ring-1 ring-gray-600 transition-[transform,height,opacity] duration-300 motion-reduce:transition-none starting:opacity-0 ${
        !expanded && index >= VISIBLE ? 'opacity-0' : ''
      }`}
      style={{
        zIndex: count - index,
        height: behind ? frontHeight : undefined,
        transform: `translateY(${offset}px) scale(${behind ? 1 - Math.min(index, VISIBLE - 1) * 0.05 : 1})`,
      }}
    >
      <div
        ref={content}
        className={`flex items-start gap-3 p-4 text-sm transition-opacity motion-reduce:transition-none ${behind ? 'opacity-0' : ''}`}
      >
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
              <a href={toast.action.href} download onClick={() => onDismiss(id)} className="mt-1 inline-block font-medium text-indigo-400 hover:underline">
                {toast.action.label}
              </a>
            ) : (
              <button
                type="button"
                onClick={() => {
                  onDismiss(id)
                  toast.action?.onClick?.()
                }}
                className="mt-1 font-medium text-indigo-400 hover:underline"
              >
                {toast.action.label}
              </button>
            ))}
        </div>
        <button type="button" onClick={() => onDismiss(id)} aria-label="Dismiss" className="text-gray-500 hover:text-gray-200">
          <XMarkIcon className="size-4" />
        </button>
      </div>
    </li>
  )
}
