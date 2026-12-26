import { Listbox, ListboxButton, ListboxOption, ListboxOptions } from '@headlessui/react'
import { CheckIcon, ChevronUpDownIcon } from '@heroicons/react/20/solid'
import type { ImportCandidate } from '../../api/seriesHooks'
import { CoverImage } from '../book/CoverImage'
import { Badge } from '../ui/Badge'

export const SKIP = 'skip'

export const candidateLabel = (c: ImportCandidate) => (c.position ? `#${c.position} ${c.title}` : c.title)

function Candidate({ candidate }: { candidate: ImportCandidate }) {
  return (
    <span className="flex min-w-0 flex-1 items-center gap-2">
      <span className="h-12 w-8 shrink-0 overflow-hidden rounded">
        <CoverImage src={candidate.coverUrl} title={candidate.title} />
      </span>
      <span className="min-w-0">
        <span className="block truncate text-sm text-gray-100">{candidateLabel(candidate)}</span>
        <Badge color={candidate.inLibrary ? 'green' : 'indigo'}>{candidate.inLibrary ? 'In library' : 'Will be added'}</Badge>
      </span>
    </span>
  )
}

interface CandidatePickerProps {
  /** A candidate key, SKIP, or '' while undecided. */
  value: string
  candidates: ImportCandidate[]
  onChange: (value: string) => void
  label: string
}

const OPTION = 'flex cursor-pointer items-center gap-2 px-3 py-2 data-focus:bg-gray-700'

export function CandidatePicker({ value, candidates, onChange, label }: CandidatePickerProps) {
  const selected = candidates.find((c) => c.key === value)
  return (
    <Listbox value={value} onChange={onChange}>
      <ListboxButton
        aria-label={label}
        className={`flex min-h-14 w-full items-center gap-2 rounded-md border bg-gray-700/60 px-2 py-1 text-left focus-visible:outline-2 focus-visible:outline-indigo-400 ${value ? 'border-gray-600' : 'border-amber-500'}`}
      >
        {selected ? (
          <Candidate candidate={selected} />
        ) : (
          <span className={`flex-1 text-sm ${value === SKIP ? 'text-gray-400' : 'text-amber-300'}`}>{value === SKIP ? 'Skip' : 'Choose a book…'}</span>
        )}
        <ChevronUpDownIcon className="size-5 shrink-0 text-gray-400" />
      </ListboxButton>
      <ListboxOptions anchor="bottom end" className="z-50 max-h-80! w-(--button-width) min-w-64 rounded-md bg-gray-800 py-1 shadow-2xl ring-1 ring-gray-600 [--anchor-gap:4px] focus:outline-none">
        <ListboxOption value={SKIP} className={`${OPTION} text-sm text-gray-300`}>
          Skip
        </ListboxOption>
        {candidates.map((candidate) => (
          <ListboxOption key={candidate.key} value={candidate.key} className={`group ${OPTION}`}>
            <Candidate candidate={candidate} />
            <CheckIcon className="invisible size-5 shrink-0 text-indigo-400 group-data-selected:visible" />
          </ListboxOption>
        ))}
      </ListboxOptions>
    </Listbox>
  )
}
