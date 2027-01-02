import { useCallback, useEffect, useState } from 'react'
import { api, errorMessage } from '../../api/client'
import type { ReleaseDTO, ReleaseProgress } from '../../api/types'

export const releaseKey = (r: ReleaseDTO) => `${r.indexerId}/${r.guid}`

interface State {
  /** In the order shown. */
  releases: ReleaseDTO[]
  /** The same releases, best first. */
  ranked: ReleaseDTO[]
  searching: boolean
  error?: string
}

const START: State = { releases: [], ranked: [], searching: true }

/** Keeps the rows already shown where they are, so none moves under the pointer, and appends the new ones. */
function append(shown: ReleaseDTO[], ranked: ReleaseDTO[]): ReleaseDTO[] {
  const incoming = new Map(ranked.map((r) => [releaseKey(r), r]))
  const kept = shown.flatMap((r) => {
    const key = releaseKey(r)
    const next = incoming.get(key)
    incoming.delete(key)
    return next ? [next] : []
  })
  return [...kept, ...incoming.values()]
}

/** An interactive search whose results arrive as the indexers answer. Leaving aborts it. */
export function useReleaseSearch(path: string) {
  const [state, setState] = useState(START)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    let finished = false
    const fail = (error: string) => setState((s) => ({ ...s, searching: false, error }))
    setState(START)
    api
      .lines<ReleaseProgress>(`${path}/releases?stream=1`, controller.signal, (line) => {
        finished = !!line.done || !!line.error
        if (line.error) return fail(line.error)
        setState((s) => ({ releases: append(s.releases, line.releases), ranked: line.releases, searching: !line.done }))
      })
      .then(() => {
        if (!finished) fail('The connection closed before the search finished')
      })
      .catch((e: unknown) => {
        if (!controller.signal.aborted) fail(errorMessage(e))
      })
    return () => controller.abort()
  }, [path, attempt])

  const sort = useCallback(() => setState((s) => ({ ...s, releases: s.ranked })), [])
  const restart = useCallback(() => setAttempt((n) => n + 1), [])
  const unsorted = !state.searching && !state.error && state.releases.some((r, i) => r !== state.ranked[i])

  return { releases: state.releases, searching: state.searching, error: state.error, unsorted, sort, restart }
}
