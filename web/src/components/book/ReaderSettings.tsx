import { Popover, PopoverButton, PopoverPanel } from '@headlessui/react'
import { useEffect, useState } from 'react'
import { Button, buttonClasses } from '../ui/Button'

const STORAGE_KEY = 'bookarr.reader.v2'
/** v1 stored the old default theme "light" for everyone; its other choices carry over. */
const LEGACY_KEY = 'bookarr.reader.v1'
const MIN_SIZE = 75
const MAX_SIZE = 200
const SIZE_STEP = 5

const OPTIONS = {
  lineHeight: { label: 'Line spacing', values: [[1.2, '1.2'], [1.5, '1.5'], [1.8, '1.8']] },
  font: { label: 'Font', values: [['original', 'Original'], ['serif', 'Serif'], ['sans', 'Sans']] },
  theme: { label: 'Theme', values: [['system', 'System'], ['light', 'Light'], ['sepia', 'Sepia'], ['dark', 'Dark']] },
  width: { label: 'Width', values: [['narrow', 'Narrow'], ['wide', 'Wide'], ['full', 'Full']] },
  margin: { label: 'Margins', values: [['s', 'S'], ['m', 'M'], ['l', 'L']] },
  pdfFit: { label: 'Fit', values: [['width', 'Width'], ['page', 'Page']] },
} as const

type Choices = { -readonly [K in keyof typeof OPTIONS]: (typeof OPTIONS)[K]['values'][number][0] }
export type ReaderPrefs = Choices & { size: number }

const DEFAULTS: ReaderPrefs = { size: 100, lineHeight: 1.5, font: 'original', theme: 'system', width: 'wide', margin: 'm', pdfFit: 'width' }

/** Stored preferences; anything missing or unknown is the default. */
function load(): ReaderPrefs {
  let stored: Record<string, unknown> = {}
  try {
    const current = localStorage.getItem(STORAGE_KEY)
    stored = Object(JSON.parse(current ?? localStorage.getItem(LEGACY_KEY) ?? '{}'))
    if (current === null) delete stored.theme
  } catch {
    // Unreadable storage or JSON: start from the defaults.
  }
  const prefs: Record<string, unknown> = { ...DEFAULTS }
  for (const [key, { values }] of Object.entries(OPTIONS)) {
    if (values.some(([value]) => value === stored[key])) prefs[key] = stored[key]
  }
  const size = Number(stored.size)
  if (size >= MIN_SIZE && size <= MAX_SIZE && size % SIZE_STEP === 0) prefs.size = size
  return prefs as ReaderPrefs
}

export function useReaderPrefs() {
  const [prefs, setPrefs] = useState(load)
  useEffect(() => {
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(prefs))
    } catch {
      // Storage full or blocked: the settings last as long as the reader is open.
    }
  }, [prefs])
  return [prefs, (patch: Partial<ReaderPrefs>) => setPrefs((p) => ({ ...p, ...patch }))] as const
}

/** The compact `rs` query value of the EPUB settings; defaults are left out. */
export function encodeReaderPrefs(p: ReaderPrefs): string {
  return [
    p.size !== DEFAULTS.size && `s${p.size}`,
    p.lineHeight !== DEFAULTS.lineHeight && `l${p.lineHeight * 10}`,
    p.font !== DEFAULTS.font && `f${p.font}`,
    p.theme !== DEFAULTS.theme && `t${p.theme}`,
    p.width !== DEFAULTS.width && `w${p.width[0]}`,
    p.margin !== DEFAULTS.margin && `m${p.margin}`,
  ]
    .filter(Boolean)
    .join('.')
}

interface ReaderSettingsProps {
  kind: 'epub' | 'pdf'
  prefs: ReaderPrefs
  onChange: (patch: Partial<ReaderPrefs>) => void
}

export function ReaderSettings({ kind, prefs, onChange }: ReaderSettingsProps) {
  const keys = kind === 'pdf' ? (['pdfFit', 'theme'] as const) : (['lineHeight', 'font', 'theme', 'width', 'margin'] as const)
  return (
    <Popover>
      <PopoverButton aria-label="Reader settings" className={buttonClasses('secondary', 'sm')}>
        Aa
      </PopoverButton>
      <PopoverPanel
        anchor="bottom end"
        transition
        className="z-50 flex w-72 flex-col gap-3 rounded-md bg-gray-800 p-3 text-sm text-gray-100 shadow-2xl ring-1 ring-gray-600 transition [--anchor-gap:0.5rem] data-closed:scale-95 data-closed:opacity-0"
      >
        {kind === 'epub' && (
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs text-gray-400">Text size</span>
            <div className="flex items-center gap-2">
              <Button variant="secondary" size="sm" aria-label="Smaller text" disabled={prefs.size <= MIN_SIZE} onClick={() => onChange({ size: prefs.size - SIZE_STEP })}>
                A−
              </Button>
              <output className="w-12 text-center tabular-nums">{prefs.size}%</output>
              <Button variant="secondary" size="sm" aria-label="Larger text" disabled={prefs.size >= MAX_SIZE} onClick={() => onChange({ size: prefs.size + SIZE_STEP })}>
                A+
              </Button>
            </div>
          </div>
        )}
        {keys.map((key) => (
          <fieldset key={key}>
            <legend className="mb-1 text-xs text-gray-400">{OPTIONS[key].label}</legend>
            <div className="flex overflow-hidden rounded-md border border-gray-600">
              {OPTIONS[key].values.map(([value, label]) => (
                <label
                  key={value}
                  className="flex-1 cursor-pointer py-1 text-center text-xs hover:bg-gray-700 has-checked:bg-indigo-600 has-focus-visible:outline-2 has-focus-visible:-outline-offset-2 has-focus-visible:outline-indigo-400"
                >
                  <input type="radio" name={`reader-${key}`} className="sr-only" checked={prefs[key] === value} onChange={() => onChange({ [key]: value })} />
                  {label}
                </label>
              ))}
            </div>
          </fieldset>
        ))}
      </PopoverPanel>
    </Popover>
  )
}
