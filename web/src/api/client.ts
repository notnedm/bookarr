export class ApiError extends Error {
  readonly status: number
  /** Seconds from the Retry-After header. */
  readonly retryAfter?: number

  constructor(status: number, message: string, retryAfter?: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.retryAfter = retryAfter
  }
}

/** Absolute URL of an /api/v1 endpoint, honouring the configured URL base. */
export function apiUrl(path: string): string {
  return new URL(`api/v1/${path}`, document.baseURI).toString()
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const response = await fetch(apiUrl(path), {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!response.ok) {
    const payload = (await response.json().catch(() => null)) as { error?: string } | null
    const retryAfter = Number(response.headers.get('Retry-After')) || undefined
    throw new ApiError(response.status, payload?.error ?? `Request failed (${response.status})`, retryAfter)
  }
  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T = void>(path: string, body?: unknown) => request<T>('POST', path, body),
  put: <T = void>(path: string, body?: unknown) => request<T>('PUT', path, body),
  del: <T = void>(path: string, body?: unknown) => request<T>('DELETE', path, body),
}

/** SWR fetcher: keys are API paths relative to /api/v1. */
export const fetcher = <T>(path: string) => api.get<T>(path)

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'Something went wrong'
}
