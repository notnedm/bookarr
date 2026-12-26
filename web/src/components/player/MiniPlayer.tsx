import { ArrowUturnLeftIcon, ArrowUturnRightIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { PauseIcon, PlayIcon } from '@heroicons/react/24/solid'
import { Link, useMatch } from 'react-router'
import { CoverImage } from '../book/CoverImage'
import { Spinner } from '../ui/feedback'
import { SKIP_SECONDS, usePlayer } from './PlayerProvider'

const ICON_BUTTON = 'rounded-full p-2 text-gray-300 hover:bg-gray-700 hover:text-white'

/** The bar above the mobile navigation while a book is open. */
export function MiniPlayer() {
  const player = usePlayer()
  const onPage = useMatch('/listen/:mediaId')?.params.mediaId
  const { book } = player
  // The full player of this very book is already on screen.
  if (!book || onPage === String(book.mediaId)) return null
  const progress = player.duration > 0 ? player.position / player.duration : 0

  return (
    <>
      <div aria-hidden className="h-16" />
      <section
        aria-label="Now playing"
        className="fixed inset-x-0 bottom-[calc(3.7rem+env(safe-area-inset-bottom))] z-30 border-t border-gray-700 bg-gray-800/95 backdrop-blur lg:bottom-0 lg:left-64"
      >
        <div className="h-0.5 bg-gray-700">
          <div className="h-full bg-indigo-500" style={{ width: `${Math.min(1, progress) * 100}%` }} />
        </div>
        <div className="flex items-center gap-2 px-3 py-2">
          <Link to={`/listen/${book.mediaId}`} className="flex min-w-0 flex-1 items-center gap-3">
            <span className="size-11 shrink-0 overflow-hidden rounded-md">
              <CoverImage src={book.coverUrl} title={book.title} />
            </span>
            <span className="min-w-0">
              <span className="block truncate text-sm font-medium text-white">{book.title}</span>
              <span className="block truncate text-xs text-gray-400">{player.error ?? book.chapters[player.chapterIndex]?.title}</span>
            </span>
          </Link>
          <button type="button" className={ICON_BUTTON} onClick={() => player.skip(-SKIP_SECONDS)} aria-label={`Back ${SKIP_SECONDS} seconds`}>
            <ArrowUturnLeftIcon className="size-5" />
          </button>
          <button type="button" className={ICON_BUTTON} onClick={player.toggle} aria-label={player.playing ? 'Pause' : 'Play'}>
            {player.buffering && player.playing ? <Spinner className="size-7" /> : player.playing ? <PauseIcon className="size-7" /> : <PlayIcon className="size-7" />}
          </button>
          <button type="button" className={`${ICON_BUTTON} hidden sm:block`} onClick={() => player.skip(SKIP_SECONDS)} aria-label={`Forward ${SKIP_SECONDS} seconds`}>
            <ArrowUturnRightIcon className="size-5" />
          </button>
          <button type="button" className={ICON_BUTTON} onClick={player.close} aria-label="Close player">
            <XMarkIcon className="size-5" />
          </button>
        </div>
      </section>
    </>
  )
}
