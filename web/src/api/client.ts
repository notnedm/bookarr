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

async function failure(response: Response): Promise<ApiError> {
  const payload = (await response.json().catch(() => null)) as { error?: string } | null
  const retryAfter = Number(response.headers.get('Retry-After')) || undefined
  return new ApiError(response.status, payload?.error ?? `Request failed (${response.status})`, retryAfter)
}

/** Reads an NDJSON response, calling onLine for each line as it arrives. */
async function lines<T>(path: string, signal: AbortSignal, onLine: (line: T) => void): Promise<void> {
  const response = await fetch(apiUrl(path), { credentials: 'same-origin', signal })
  if (!response.ok) throw await failure(response)
  const reader = response.body!.pipeThrough(new TextDecoderStream()).getReader()
  let buffer = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) return
    const parts = (buffer + value).split('\n')
    buffer = parts.pop()!
    for (const part of parts) onLine(JSON.parse(part) as T)
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const response = await fetch(apiUrl(path), {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!response.ok) throw await failure(response)
  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const api = {
  lines,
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
