import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { replayProgress, resumePoint, saveProgress, trackUrl, type ListenDTO } from '../../api/listenHooks'
import { useAuth } from '../../auth/AuthProvider'
import { imageSrc } from '../../lib/imageSrc'

export const RATES = [0.75, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2]
export const SKIP_SECONDS = 30
export type SleepOption = 15 | 30 | 45 | 60 | 'chapter'

const RATE_KEY = 'bookarr.player.rate'
const SAVE_EVERY_MS = 15_000
const FADE_SECONDS = 10

interface Sleep {
  option: SleepOption
  /** Epoch ms for a duration; book position in seconds for "end of chapter". */
  until: number
}

interface Player {
  book?: ListenDTO
  playing: boolean
  buffering: boolean
  /** Seconds from the start of the book. */
  position: number
  duration: number
  chapterIndex: number
  rate: number
  sleep?: SleepOption
  error?: string
  /** Opens a book at its saved position; the same book only picks up a newer position. */
  load: (book: ListenDTO, autoplay?: boolean) => void
  toggle: () => void
  seek: (seconds: number) => void
  skip: (seconds: number) => void
  previousChapter: () => void
  nextChapter: () => void
  setRate: (rate: number) => void
  setSleep: (option: SleepOption | undefined) => void
  close: () => void
}

const PlayerContext = createContext<Player | null>(null)

export function usePlayer(): Player {
  const player = useContext(PlayerContext)
  if (!player) throw new Error('usePlayer must be used inside PlayerProvider')
  return player
}

/** The last entry starting at or before position. */
function indexAt<T>(list: T[], position: number, start: (item: T) => number): number {
  let index = 0
  while (index + 1 < list.length && start(list[index + 1]) <= position + 0.05) index++
  return index
}

const chapterAt = (book: ListenDTO, position: number) => indexAt(book.chapters, position, (c) => c.startSeconds)

/** Owns the one audio element, which outlives route changes. */
export function PlayerProvider({ children }: { children: ReactNode }) {
  const userId = useAuth().user.id
  const audioRef = useRef<HTMLAudioElement>(null)
  const [book, setBook] = useState<ListenDTO>()
  const [position, setPosition] = useState(0)
  const [playing, setPlaying] = useState(false)
  const [buffering, setBuffering] = useState(false)
  const [error, setError] = useState<string>()
  const [mediaDuration, setMediaDuration] = useState(0)
  const [rate, setRateState] = useState(() => {
    const stored = Number(localStorage.getItem(RATE_KEY))
    return RATES.includes(stored) ? stored : 1
  })
  const [sleep, setSleepState] = useState<Sleep>()

  // The audio events and timers read these, not the last render's state.
  const current = useRef<ListenDTO>(undefined)
  const track = useRef(0)
  const pending = useRef<number>(undefined) // seek waiting for metadata
  const at = useRef(0)
  const unsaved = useRef(false)
  const sleeping = useRef<Sleep>(undefined)

  // A file whose headers gave no duration is measured by the browser.
  const duration = book ? book.durationSeconds || (book.tracks.length === 1 ? mediaDuration : 0) : 0

  function move(seconds: number) {
    at.current = seconds
    setPosition(seconds)
  }

  function save(finished = false) {
    if (!current.current || !unsaved.current) return
    unsaved.current = false
    saveProgress(userId, current.current.mediaId, at.current, finished)
  }

  function play() {
    audioRef.current?.play().catch((e: unknown) => {
      // Autoplay refusals and superseded loads leave the player paused.
      if (e instanceof DOMException && (e.name === 'NotAllowedError' || e.name === 'AbortError')) return
      setError("This audio can't be played.")
    })
  }

  function openTrack(index: number, within: number, autoplay: boolean) {
    const audio = audioRef.current
    const next = current.current
    if (!audio || !next?.tracks[index]) return
    track.current = index
    pending.current = within
    move(next.tracks[index].offsetSeconds + within)
    setError(undefined)
    audio.src = trackUrl(next.mediaId, next.tracks[index])
    if (autoplay) play()
  }

  function jump(seconds: number) {
    const audio = audioRef.current
    const open = current.current
    if (!audio || !open) return
    const end = open.durationSeconds || audio.duration || seconds
    const target = Math.min(Math.max(seconds, 0), end)
    const index = indexAt(open.tracks, target, (t) => t.offsetSeconds)
    const within = target - open.tracks[index].offsetSeconds
    if (index !== track.current) openTrack(index, within, !audio.paused)
    else if (audio.readyState === 0) pending.current = within
    else audio.currentTime = within
    move(target)
  }

  function seek(seconds: number) {
    jump(seconds)
    unsaved.current = true
    if (sleeping.current?.option === 'chapter') setSleep('chapter')
    if (audioRef.current?.paused) save()
  }

  function load(next: ListenDTO, autoplay = false) {
    const audio = audioRef.current
    if (!audio) return
    const point = resumePoint(userId, next)
    const start = point && !point.finished && point.positionSeconds < (next.durationSeconds || Infinity) ? point.positionSeconds : 0
    const open = current.current
    if (open?.mediaId === next.mediaId && open.tracks[track.current]?.fileId === next.tracks[track.current]?.fileId) {
      current.current = next
      setBook(next)
      // Listened further on another device since this one paused.
      if (audio.paused && start > 0 && Math.abs(start - at.current) > 2) jump(start)
      if (autoplay) play()
      return
    }
    save()
    current.current = next
    setBook(next)
    setMediaDuration(0)
    unsaved.current = false
    setSleep(undefined)
    const index = indexAt(next.tracks, start, (t) => t.offsetSeconds)
    openTrack(index, start - next.tracks[index].offsetSeconds, autoplay)
  }

  function toggle() {
    const audio = audioRef.current
    if (!audio || !current.current) return
    if (!audio.paused) {
      audio.pause()
      return
    }
    // A timer that ran out while paused must not stop playback at once.
    const timer = sleeping.current
    if (timer && timer.option !== 'chapter' && timer.until <= Date.now()) setSleep(undefined)
    if (audio.error) openTrack(track.current, at.current - current.current.tracks[track.current].offsetSeconds, true)
    else if (audio.ended && track.current === current.current.tracks.length - 1) {
      openTrack(0, 0, true)
    } else play()
  }

  const skip = (seconds: number) => seek(at.current + seconds)

  function previousChapter() {
    const open = current.current
    if (!open?.chapters.length) return
    const index = chapterAt(open, at.current)
    // Like a CD player: restart the chapter unless it has only just begun.
    const back = at.current - open.chapters[index].startSeconds > 3 ? index : Math.max(0, index - 1)
    seek(open.chapters[back].startSeconds)
  }

  function nextChapter() {
    const open = current.current
    const next = open?.chapters[chapterAt(open, at.current) + 1]
    if (next) seek(next.startSeconds)
  }

  function setRate(value: number) {
    localStorage.setItem(RATE_KEY, String(value))
    setRateState(value)
  }

  function setSleep(option: SleepOption | undefined) {
    const open = current.current
    let timer: Sleep | undefined
    if (option === 'chapter') {
      const chapter = open?.chapters[chapterAt(open, at.current)]
      if (chapter && chapter.endSeconds > at.current) timer = { option, until: chapter.endSeconds }
    } else if (option) {
      timer = { option, until: Date.now() + option * 60_000 }
    }
    sleeping.current = timer
    setSleepState(timer)
    if (audioRef.current) audioRef.current.volume = 1
  }

  function close() {
    const audio = audioRef.current
    if (!audio) return
    audio.pause()
    save()
    setSleep(undefined)
    current.current = undefined
    audio.removeAttribute('src')
    audio.load()
    setBook(undefined)
    setPlaying(false)
    setBuffering(false)
    setError(undefined)
    move(0)
  }

  function onTimeUpdate() {
    const audio = audioRef.current
    const open = current.current
    if (!audio || !open || pending.current !== undefined) return
    const now = open.tracks[track.current].offsetSeconds + audio.currentTime
    if (now !== at.current) {
      move(now)
      if (!audio.paused) unsaved.current = true
    }
    const timer = sleeping.current
    if (timer && !audio.paused) {
      const left = timer.option === 'chapter' ? (timer.until - now) / audio.playbackRate : (timer.until - Date.now()) / 1000
      if (left <= 0) {
        audio.pause()
        setSleep(undefined)
      } else {
        audio.volume = Math.min(1, left / FADE_SECONDS) // read-only on iOS
      }
    }
    const total = open.durationSeconds || audio.duration
    if ('mediaSession' in navigator && total > 0) {
      navigator.mediaSession.setPositionState({ duration: total, position: Math.min(now, total), playbackRate: audio.playbackRate })
    }
  }

  function onEnded() {
    const open = current.current
    if (!open) return
    const finishedTrack = open.tracks[track.current]
    const next = track.current + 1
    if (next >= open.tracks.length) {
      move(open.durationSeconds || at.current)
      unsaved.current = true
      setSleep(undefined)
      save(true)
      return
    }
    const timer = sleeping.current
    const asleep = timer?.option === 'chapter' && timer.until <= finishedTrack.offsetSeconds + finishedTrack.durationSeconds + 1
    if (asleep) setSleep(undefined)
    openTrack(next, 0, !asleep)
  }

  // Handlers registered once call the current closures through this.
  const actions = useRef({ save, toggle, skip, seek, previousChapter, nextChapter, close })
  useEffect(() => {
    actions.current = { save, toggle, skip, seek, previousChapter, nextChapter, close }
  })

  useEffect(() => {
    const audio = audioRef.current
    if (!audio) return
    audio.defaultPlaybackRate = rate // survives a new src
    audio.playbackRate = rate
  }, [rate])

  useEffect(() => {
    if (!playing) return
    const timer = window.setInterval(() => actions.current.save(), SAVE_EVERY_MS)
    return () => window.clearInterval(timer)
  }, [playing])

  useEffect(() => {
    const flush = () => actions.current.save()
    const hidden = () => document.visibilityState === 'hidden' && flush()
    const online = () => void replayProgress(userId)
    window.addEventListener('pagehide', flush)
    document.addEventListener('visibilitychange', hidden)
    window.addEventListener('online', online)
    online()
    return () => {
      flush() // signing out unmounts the player
      window.removeEventListener('pagehide', flush)
      document.removeEventListener('visibilitychange', hidden)
      window.removeEventListener('online', online)
    }
  }, [userId])

  const chapterIndex = book ? chapterAt(book, position) : 0
  const chapterTitle = book?.chapters[chapterIndex]?.title

  useEffect(() => {
    if (!('mediaSession' in navigator)) return
    const session = navigator.mediaSession
    const handlers: [MediaSessionAction, MediaSessionActionHandler][] = [
      ['play', () => audioRef.current?.paused && actions.current.toggle()],
      ['pause', () => audioRef.current?.pause()],
      ['seekbackward', (d) => actions.current.skip(-(d.seekOffset ?? SKIP_SECONDS))],
      ['seekforward', (d) => actions.current.skip(d.seekOffset ?? SKIP_SECONDS)],
      ['previoustrack', () => actions.current.previousChapter()],
      ['nexttrack', () => actions.current.nextChapter()],
      ['seekto', (d) => d.seekTime !== undefined && actions.current.seek(d.seekTime)],
      ['stop', () => actions.current.close()],
    ]
    for (const [action, handler] of handlers) session.setActionHandler(action, handler)
    return () => {
      for (const [action] of handlers) session.setActionHandler(action, null)
      session.metadata = null
    }
  }, [])

  useEffect(() => {
    if (!('mediaSession' in navigator)) return
    navigator.mediaSession.metadata = book
      ? new MediaMetadata({
          title: chapterTitle || book.title,
          artist: book.authors.join(', '),
          album: book.title,
          artwork: book.coverUrl ? [{ src: new URL(imageSrc(book.coverUrl), document.baseURI).href }] : [],
        })
      : null
  }, [book, chapterTitle])

  useEffect(() => {
    if ('mediaSession' in navigator) navigator.mediaSession.playbackState = !book ? 'none' : playing ? 'playing' : 'paused'
  }, [book, playing])

  const player: Player = {
    book,
    playing,
    buffering,
    position,
    duration,
    chapterIndex,
    rate,
    sleep: sleep?.option,
    error,
    load,
    toggle,
    seek,
    skip,
    previousChapter,
    nextChapter,
    setRate,
    setSleep,
    close,
  }

  return (
    <PlayerContext.Provider value={player}>
      {children}
      <audio
        ref={audioRef}
        preload="metadata"
        onLoadedMetadata={(e) => {
          const audio = e.currentTarget
          if (Number.isFinite(audio.duration)) setMediaDuration(audio.duration)
          if (pending.current !== undefined) audio.currentTime = pending.current
          pending.current = undefined
        }}
        onTimeUpdate={onTimeUpdate}
        onPlay={() => setPlaying(true)}
        onPause={() => {
          setPlaying(false)
          save()
        }}
        onEnded={onEnded}
        onWaiting={() => setBuffering(true)}
        onPlaying={() => setBuffering(false)}
        onCanPlay={() => setBuffering(false)}
        onError={() => {
          if (!current.current) return
          setPlaying(false)
          setBuffering(false)
          setError(navigator.onLine ? "This audio can't be played." : "This part isn't saved for offline listening.")
        }}
      />
    </PlayerContext.Provider>
  )
}
