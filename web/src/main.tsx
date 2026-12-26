import '@fontsource-variable/inter'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { RouterProvider } from 'react-router'
import { mutate, SWRConfig } from 'swr'
import { ApiError, fetcher } from './api/client'
import { ToastProvider } from './components/ui/Toast'
import './index.css'
import { router } from './router'

// Relative to <base href>, so the worker's scope follows a URL base.
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    const scope = new URL('./', document.baseURI).pathname
    navigator.serviceWorker.register(new URL('sw.js', document.baseURI), { scope }).catch((error: unknown) => {
      console.warn('Service worker registration failed', error)
    })
  })
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <SWRConfig
      value={{
        fetcher,
        errorRetryCount: 2,
        shouldRetryOnError: (error) => !(error instanceof ApiError) || error.status >= 500,
        // An expired session surfaces on any request: re-check auth, which redirects to login.
        onError: (error, key) => {
          if (error instanceof ApiError && error.status === 401 && key !== 'auth/me') void mutate('auth/me')
        },
      }}
    >
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </SWRConfig>
  </StrictMode>,
)
