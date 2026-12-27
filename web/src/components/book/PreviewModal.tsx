import { Dialog, DialogPanel, DialogTitle } from '@headlessui/react'
import { ArrowDownTrayIcon, ChevronLeftIcon, ChevronRightIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useEffect, useState } from 'react'
import { createPreview, previewUrl, type PreviewDTO } from '../../api/bookHooks'
import { apiUrl, errorMessage } from '../../api/client'
import type { MediaFileDTO } from '../../api/types'
import { Button, buttonClasses } from '../ui/Button'
import { Spinner } from '../ui/feedback'
import { Select } from '../ui/form'
import { encodeReaderPrefs, ReaderSettings, useReaderPrefs, type ReaderPrefs } from './ReaderSettings'

/** Modal chrome and page background per reader theme. */
const THEMES: Record<ReaderPrefs['theme'], { panel: string; header: string; page: string }> = {
  system: {
    panel: 'bg-gray-900 dark:bg-black',
    header: 'border-gray-700 bg-gray-800 dark:border-gray-800 dark:bg-gray-950',
    page: 'bg-white dark:bg-gray-900',
  },
  light: { panel: 'bg-gray-900', header: 'border-gray-700 bg-gray-800', page: 'bg-white' },
  sepia: { panel: 'bg-[#f4ecd8]', header: 'border-[#7a624d] bg-[#4a3828]', page: 'bg-[#f4ecd8]' },
  dark: { panel: 'bg-black', header: 'border-gray-800 bg-gray-950', page: 'bg-gray-900' },
}

interface PreviewModalProps {
  /** The EPUB or PDF to show. */
  source: MediaFileDTO
  /** The file the header's download button gets: the row the preview was opened from. */
  file: MediaFileDTO
  onClose: () => void
}

/** Full-screen reader for an EPUB or PDF of the library; mounted while open. */
export function PreviewModal({ source, file, onClose }: PreviewModalProps) {
  const [preview, setPreview] = useState<PreviewDTO>()
  const [error, setError] = useState<string>()
  /** The shown place of an EPUB; empty means the first chapter. */
  const [place, setPlace] = useState('')
  const [prefs, setPrefs] = useReaderPrefs()
  const theme = THEMES[prefs.theme]

  useEffect(() => {
    let current = true
    createPreview(source.id).then(
      (p) => current && setPreview(p),
      (e) => current && setError(errorMessage(e)),
    )
    return () => {
      current = false
    }
  }, [source.id])

  const spine = preview?.spine ?? []
  const href = place || spine[0]?.href
  const chapter = spine.findIndex((s) => s.href === href?.split('#')[0])
  const contents = preview?.toc?.length ? preview.toc : spine.map((s, i) => ({ ...s, title: s.title || `Section ${i + 1}` }))
  const exact = contents.findIndex((c) => c.href === href)
  const selected = exact >= 0 ? exact : contents.findIndex((c) => c.href.split('#')[0] === href?.split('#')[0])

  const previous = chapter > 0 ? spine[chapter - 1].href : undefined
  const next = spine[chapter + 1]?.href

  let src: string | undefined
  if (preview?.kind === 'pdf') {
    src = `${previewUrl(preview.token, 'pdf')}#${prefs.pdfFit === 'page' ? 'zoom=page-fit' : 'view=FitH'}`
  } else if (preview) {
    const url = new URL(previewUrl(preview.token, `res/${href}`))
    const rs = encodeReaderPrefs(prefs)
    if (rs) url.searchParams.set('rs', rs)
    src = url.toString()
  }

  // Keys pressed inside the sandboxed chapter don't reach this window.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.target instanceof HTMLInputElement || e.target instanceof HTMLSelectElement || e.altKey || e.ctrlKey || e.metaKey) return
      const to = e.key === 'ArrowLeft' ? previous : e.key === 'ArrowRight' ? next : undefined
      if (!to) return
      e.preventDefault()
      setPlace(to)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [previous, next])

  return (
    <Dialog open onClose={onClose} className="relative z-50">
      <DialogPanel className={`fixed inset-0 flex flex-col ${theme.panel}`}>
        <header className={`flex flex-wrap items-center gap-2 border-b px-3 py-2 ${theme.header}`}>
          <DialogTitle className="min-w-0 flex-1 truncate font-bold text-white">{preview?.title ?? file.name}</DialogTitle>
          {preview?.kind === 'epub' && (
            <div className="order-last flex w-full items-center gap-2 sm:order-none sm:w-auto">
              <Button variant="secondary" size="sm" aria-label="Previous chapter" disabled={!previous} onClick={() => setPlace(previous!)}>
                <ChevronLeftIcon />
              </Button>
              <Select
                aria-label="Table of contents"
                className="min-w-0 flex-1 py-1! sm:w-64 sm:flex-none"
                value={selected}
                onChange={(e) => setPlace(contents[Number(e.target.value)].href)}
              >
                {selected < 0 && (
                  <option value={-1}>
                    Section {chapter + 1} of {spine.length}
                  </option>
                )}
                {contents.map((entry, i) => (
                  <option key={i} value={i}>
                    {'\u00a0\u00a0'.repeat(entry.level ?? 0) + entry.title}
                  </option>
                ))}
              </Select>
              <Button variant="secondary" size="sm" aria-label="Next chapter" disabled={!next} onClick={() => setPlace(next!)}>
                <ChevronRightIcon />
              </Button>
            </div>
          )}
          {preview && <ReaderSettings kind={preview.kind} prefs={prefs} onChange={setPrefs} />}
          <a href={apiUrl(`files/${file.id}/download`)} download className={buttonClasses('primary', 'sm')}>
            <ArrowDownTrayIcon />
            Download
          </a>
          <Button variant="ghost" size="sm" aria-label="Close preview" data-autofocus onClick={onClose}>
            <XMarkIcon />
          </Button>
        </header>
        {error ? (
          <p role="alert" className="m-auto px-4 text-center text-sm text-red-300">
            {error}
          </p>
        ) : !preview ? (
          <Spinner className="m-auto size-8" />
        ) : preview.kind === 'pdf' ? (
          // Remounted per fit: viewers ignore a changed fragment.
          <iframe key={src} title={preview.title} src={src} className="min-h-0 w-full flex-1" />
        ) : (
          // Remounted per place and setting: changing src would add browser history entries.
          <iframe key={src} title={preview.title} sandbox="" src={src} className={`min-h-0 w-full flex-1 ${theme.page}`} />
        )}
      </DialogPanel>
    </Dialog>
  )
}
