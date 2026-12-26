import { ArrowUturnLeftIcon, ArrowUturnRightIcon, BackwardIcon, ForwardIcon } from '@heroicons/react/24/outline'
import { PauseIcon, PlayIcon } from '@heroicons/react/24/solid'
import { useEffect, useState } from 'react'
import { Link, useParams } from 'react-router'
import { errorMessage } from '../api/client'
import { useListen, type ListenDTO } from '../api/listenHooks'
import { useAuth } from '../auth/AuthProvider'
import { CoverImage } from '../components/book/CoverImage'
import { offlineKey, useOffline } from '../components/player/offline'
import { OfflinePanel } from '../components/player/OfflinePanel'
import { RATES, SKIP_SECONDS, usePlayer, type SleepOption } from '../components/player/PlayerProvider'
import { formatClock } from '../components/player/time'
import { Button } from '../components/ui/Button'
import { EmptyState, Spinner } from '../components/ui/feedback'
import { Select } from '../components/ui/form'
import { formatDuration } from '../components/ui/format'

export function ListenPage() {
  const mediaId = Number(useParams().mediaId)
  const userId = useAuth().user.id
  const { data, error, isValidating } = useListen(mediaId)
  // Offline, a saved book opens even when its cached response is gone.
  const stored = useOffline().saved[offlineKey(userId, mediaId)]?.book
  const book = data?.mediaId === mediaId ? data : error ? stored : undefined
  const player = usePlayer()
  const open = player.book?.mediaId === mediaId
  const { load, playing } = player

  // Open the book, unless another one is playing: that needs a tap. Waiting for
  // the revalidation keeps a stale cached position from being resumed. Runs once per response.
  useEffect(() => {
    if (book && !isValidating && !playing) load(book)
  }, [book, isValidating])

  if (!book) {
    if (error || !(mediaId > 0)) {
      return <EmptyState title="Can't open this audiobook" description={error ? errorMessage(error) : 'No such audiobook.'} />
    }
    return (
      <div className="flex justify-center py-16">
        <Spinner className="size-10" />
      </div>
    )
  }

  return (
    <div className="mx-auto max-w-3xl space-y-6 pt-4">
      <header className="flex flex-col items-center gap-4 text-center">
        <div className="aspect-square w-56 overflow-hidden rounded-xl shadow-2xl sm:w-72">
          <CoverImage src={book.coverUrl} title={book.title} />
        </div>
        <div>
          <h1 className="text-2xl font-bold text-white">
            <Link to={`/book/${encodeURIComponent(book.foreignId)}`} className="hover:text-indigo-300">
              {book.title}
            </Link>
          </h1>
          <p className="text-gray-300">{book.authors.join(', ')}</p>
          {book.narrators.length > 0 && <p className="text-sm text-gray-500">Narrated by {book.narrators.join(', ')}</p>}
        </div>
      </header>

      {open ? (
        <Controls />
      ) : (
        <div className="flex justify-center">
          <Button size="lg" onClick={() => load(book, true)}>
            <PlayIcon />
            Play this book
          </Button>
        </div>
      )}

      <OfflinePanel book={book} />
      <Chapters book={book} />
    </div>
  )
}

const ROUND = 'rounded-full p-3 text-gray-300 hover:bg-gray-800 hover:text-white'

function Controls() {
  const player = usePlayer()
  const { position, duration } = player
  const book = player.book!
  // The scrubber spans the chapter: a whole book is too long to aim within.
  const chapter = book.chapters[player.chapterIndex]
  const scoped = chapter && chapter.endSeconds > chapter.startSeconds
  const start = scoped ? chapter.startSeconds : 0
  const end = scoped ? chapter.endSeconds : duration
  const [drag, setDrag] = useState<number>()
  const shown = drag ?? Math.min(Math.max(position, start), end)

  function commit() {
    if (drag === undefined) return
    player.seek(drag)
    setDrag(undefined)
  }

  return (
    <section aria-label="Player" className="space-y-4">
      {player.error && <p className="text-center text-sm text-red-400">{player.error}</p>}
      <div>
        <p className="mb-1 truncate text-center text-sm font-medium text-indigo-300">{chapter?.title}</p>
        <input
          type="range"
          aria-label="Position"
          aria-valuetext={formatClock(shown - start)}
          className="w-full accent-indigo-500"
          min={start}
          max={end || 1}
          step={1}
          value={shown}
          onChange={(e) => setDrag(Number(e.target.value))}
          onPointerUp={commit}
          onKeyUp={commit}
          onBlur={commit}
        />
        <div className="flex justify-between text-xs text-gray-400 tabular-nums">
          <span>{formatClock(shown - start)}</span>
          {duration > 0 && <span>{formatDuration(duration - position)} left in book</span>}
          <span>-{formatClock(end - shown)}</span>
        </div>
      </div>

      <div className="flex items-center justify-center gap-2 sm:gap-4">
        <button type="button" className={ROUND} onClick={player.previousChapter} aria-label="Previous chapter">
          <BackwardIcon className="size-6" />
        </button>
        <button type="button" className={ROUND} onClick={() => player.skip(-SKIP_SECONDS)} aria-label={`Back ${SKIP_SECONDS} seconds`}>
          <ArrowUturnLeftIcon className="size-6" />
        </button>
        <button type="button" className="rounded-full bg-indigo-600 p-4 text-white hover:bg-indigo-500" onClick={player.toggle} aria-label={player.playing ? 'Pause' : 'Play'}>
          {player.buffering && player.playing ? <Spinner className="size-9" /> : player.playing ? <PauseIcon className="size-9" /> : <PlayIcon className="size-9" />}
        </button>
        <button type="button" className={ROUND} onClick={() => player.skip(SKIP_SECONDS)} aria-label={`Forward ${SKIP_SECONDS} seconds`}>
          <ArrowUturnRightIcon className="size-6" />
        </button>
        <button type="button" className={ROUND} onClick={player.nextChapter} aria-label="Next chapter">
          <ForwardIcon className="size-6" />
        </button>
      </div>

      <div className="flex flex-wrap justify-center gap-4 text-sm text-gray-400">
        <label className="flex items-center gap-2">
          Speed
          <Select value={player.rate} onChange={(e) => player.setRate(Number(e.target.value))}>
            {RATES.map((r) => (
              <option key={r} value={r}>
                {r}×
              </option>
            ))}
          </Select>
        </label>
        <label className="flex items-center gap-2">
          Sleep timer
          <Select
            value={player.sleep ?? ''}
            onChange={(e) => {
              const value = e.target.value
              player.setSleep(value ? ((value === 'chapter' ? value : Number(value)) as SleepOption) : undefined)
            }}
          >
            <option value="">Off</option>
            {[15, 30, 45, 60].map((m) => (
              <option key={m} value={m}>
                {m} minutes
              </option>
            ))}
            <option value="chapter">End of chapter</option>
          </Select>
        </label>
      </div>
    </section>
  )
}

function Chapters({ book }: { book: ListenDTO }) {
  const player = usePlayer()
  const open = player.book?.mediaId === book.mediaId
  return (
    <section aria-label="Chapters" className="rounded-xl bg-gray-800 ring-1 ring-gray-700">
      <h2 className="px-5 py-3 text-lg font-bold text-white">Chapters</h2>
      <ol className="divide-y divide-gray-700 border-t border-gray-700">
        {book.chapters.map((chapter, i) => {
          const active = open && i === player.chapterIndex
          return (
            <li key={i}>
              <button
                type="button"
                disabled={!open}
                aria-current={active || undefined}
                onClick={() => player.seek(chapter.startSeconds)}
                className={`flex w-full items-center gap-3 px-5 py-2.5 text-left text-sm ${active ? 'bg-indigo-500/15 text-indigo-300' : 'text-gray-300 enabled:hover:bg-gray-700/50'}`}
              >
                <span className="min-w-0 flex-1 truncate">{chapter.title}</span>
                <span className="text-xs text-gray-500 tabular-nums">{formatClock(chapter.endSeconds - chapter.startSeconds)}</span>
              </button>
            </li>
          )
        })}
      </ol>
    </section>
  )
}
