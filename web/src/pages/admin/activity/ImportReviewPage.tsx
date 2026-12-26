import { ExclamationTriangleIcon } from '@heroicons/react/24/outline'
import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import useSWR from 'swr'
import { api, errorMessage } from '../../../api/client'
import type { ImportAssignment, ImportPreview, ImportRequest, ImportReview, ReviewFile } from '../../../api/seriesHooks'
import { CandidatePicker, candidateLabel, SKIP } from '../../../components/admin/CandidatePicker'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { MediaPill } from '../../../components/ui/Badge'
import { Button, buttonClasses } from '../../../components/ui/Button'
import { EmptyState, Spinner } from '../../../components/ui/feedback'
import { formatBytes } from '../../../components/ui/format'

/** Suggestions at least this confident are preselected. */
const CONFIDENT = 0.8
const PREVIEW_DELAY_MS = 400

export function ImportReviewPage() {
  const { id = '' } = useParams()
  const path = `queue/${encodeURIComponent(id)}`
  // An array key keeps revalidateAll from listing an already imported download.
  const { data, error } = useSWR(['importReview', path], () => api.get<ImportReview>(`${path}/files`), { revalidateOnFocus: false })

  return (
    <Loadable data={data} error={error}>
      {(review) => <Review key={path} path={path} review={review} />}
    </Loadable>
  )
}

/** Files that must go to the same book: a folder, or one loose file. */
interface Unit {
  id: string
  name: string
  grouped: boolean
  files: ReviewFile[]
}

function groupFiles(files: ReviewFile[]): Unit[] {
  const units = new Map<string, Unit>()
  for (const file of files) {
    const id = file.group ? `group:${file.group}` : `file:${file.path}`
    const unit = units.get(id)
    if (unit) unit.files.push(file)
    else units.set(id, { id, name: file.group || file.name, grouped: !!file.group, files: [file] })
  }
  return [...units.values()]
}

function useDebounced<T>(value: T, delay: number): T {
  const [debounced, setDebounced] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), delay)
    return () => clearTimeout(timer)
  }, [value, delay])
  return debounced
}

const plural = (count: number, noun: string) => `${count} ${noun}${count === 1 ? '' : 's'}`

function Review({ path, review }: { path: string; review: ImportReview }) {
  const [chosen, setChosen] = useState<Record<string, string>>({})
  const { busy, run } = useAction()
  const navigate = useNavigate()

  const byKey = new Map(review.candidates.map((c) => [c.key, c]))
  const assignments: ImportAssignment[] = []
  const skip: string[] = []
  const used = new Set<string>()
  let undecided = 0

  const units = groupFiles(review.files).map((unit) => {
    const suggestion = unit.files.find((f) => f.suggestion && byKey.has(f.suggestion.key))?.suggestion
    const value = chosen[unit.id] ?? (suggestion && suggestion.confidence >= CONFIDENT ? suggestion.key : '')
    const candidate = byKey.get(value)
    for (const file of unit.files) {
      if (value === SKIP) skip.push(file.path)
      else if (!candidate) undecided++
      else {
        // A candidate's mediaId belongs to the download's media type; other files go by work.
        const target = candidate.mediaId && file.mediaType === review.mediaType ? { mediaId: candidate.mediaId } : { foreignId: candidate.foreignId }
        assignments.push({ path: file.path, mediaType: file.mediaType, ...target })
      }
    }
    if (candidate) used.add(candidate.key)
    return { ...unit, value, suggestion }
  })

  const body = JSON.stringify({ assignments, skip } satisfies ImportRequest)
  const previewBody = useDebounced(body, PREVIEW_DELAY_MS)
  const preview = useSWR(
    assignments.length ? ['importPreview', path, previewBody] : null,
    () => api.post<ImportPreview>(`${path}/import/preview`, JSON.parse(previewBody)),
    { keepPreviousData: true, revalidateOnFocus: false, shouldRetryOnError: false },
  )
  const pending = body !== previewBody || preview.isLoading
  const items = new Map(preview.data?.items.map((item) => [item.path, item]))
  const errors = preview.data?.errors ?? []
  const conflicts = assignments.filter((a) => items.get(a.path)?.conflict).length
  const blocked = undecided > 0 || assignments.length === 0 || pending || !!preview.error || conflicts > 0 || errors.length > 0

  const inLibrary = [...used].filter((key) => byKey.get(key)!.inLibrary).length
  const summary = [
    plural(used.size, 'book'),
    `${inLibrary} already in library`,
    `${used.size - inLibrary} will be added`,
    `${plural(skip.length, 'file')} skipped`,
    undecided ? `${plural(undecided, 'file')} unassigned` : '',
    conflicts ? plural(conflicts, 'conflict') : '',
  ].filter(Boolean)

  async function submit() {
    if (await run('import', () => api.post(`${path}/import`, JSON.parse(body)), 'Files imported')) navigate('/activity/queue')
  }

  if (review.files.length === 0) return <EmptyState title="No importable files" />

  return (
    <div className="space-y-4">
      <div>
        <h2 className="flex items-center gap-2 text-xl font-bold text-white">
          Review import
          <MediaPill type={review.mediaType} />
        </h2>
        <p className="text-sm break-all text-gray-400">{review.title}</p>
      </div>

      <ul className="space-y-3">
        {units.map((unit) => {
          const hint = !unit.value && unit.suggestion ? byKey.get(unit.suggestion.key) : undefined
          return (
            <li key={unit.id} className="rounded-xl bg-gray-800 p-4 ring-1 ring-gray-700">
              <div className="flex flex-col gap-3 md:flex-row md:items-start">
                <div className="min-w-0 flex-1">
                  <p className="font-semibold break-all text-white">{unit.name}</p>
                  {unit.grouped && (
                    <p className="text-xs text-gray-500">
                      {plural(unit.files.length, 'file')} · {formatBytes(unit.files.reduce((sum, f) => sum + f.size, 0))}
                    </p>
                  )}
                </div>
                <div className="w-full shrink-0 md:w-80">
                  <CandidatePicker label={`Book for ${unit.name}`} value={unit.value} candidates={review.candidates} onChange={(value) => setChosen((c) => ({ ...c, [unit.id]: value }))} />
                  {hint && (
                    <button type="button" title={unit.suggestion!.reason} onClick={() => setChosen((c) => ({ ...c, [unit.id]: hint.key }))} className="mt-1 text-left text-xs text-amber-300 hover:underline">
                      Suggested: {candidateLabel(hint)} — use
                    </button>
                  )}
                </div>
              </div>
              <ul className={`mt-3 divide-y divide-gray-700 border-t border-gray-700 ${unit.grouped ? 'max-h-64 overflow-y-auto' : ''}`}>
                {unit.files.map((file) => {
                  const item = unit.value && unit.value !== SKIP ? items.get(file.path) : undefined
                  return (
                    <li key={file.path} className="grid gap-x-4 gap-y-1 py-2 text-xs md:grid-cols-2">
                      <div className="min-w-0">
                        <p className="break-all text-gray-300" title={file.path}>
                          {file.name}
                        </p>
                        <p className="text-gray-500">
                          {file.format.toUpperCase()} · {formatBytes(file.size)}
                        </p>
                      </div>
                      <div className="min-w-0">
                        <p className="text-gray-500">Destination</p>
                        <p className={`font-mono break-all ${pending ? 'text-gray-600' : 'text-gray-400'}`}>{unit.value === SKIP ? 'Skipped' : item?.destination || '—'}</p>
                        {item?.conflict && <p className="break-words text-red-400">{item.conflict}</p>}
                      </div>
                    </li>
                  )
                })}
              </ul>
            </li>
          )
        })}
      </ul>

      <div className="sticky bottom-16 z-10 space-y-2 rounded-xl bg-gray-800 p-4 shadow-2xl ring-1 ring-gray-600 lg:bottom-4">
        {errors.map((message) => (
          <p key={message} role="alert" className="text-sm break-words text-red-400">
            {message}
          </p>
        ))}
        {preview.error && (
          <p role="alert" className="flex flex-wrap items-center gap-2 text-sm text-red-400">
            <ExclamationTriangleIcon className="size-5" />
            Preview failed: {errorMessage(preview.error)}
            <Button size="sm" variant="secondary" onClick={() => void preview.mutate()}>
              Retry
            </Button>
          </p>
        )}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p role="status" className="flex items-center gap-2 text-sm text-gray-300">
            {pending && assignments.length > 0 && <Spinner className="size-4" />}
            {summary.join(' · ')}
          </p>
          <div className="flex gap-2">
            <Link to="/activity/queue" className={buttonClasses('secondary')}>
              Cancel
            </Link>
            <Button loading={!!busy} disabled={blocked} onClick={() => void submit()}>
              Import
            </Button>
          </div>
        </div>
      </div>
    </div>
  )
}
