import { Checkbox } from '../ui/form'
import { languageName } from '../ui/format'

const CODES = ['en', 'de', 'fr', 'es', 'it', 'pt', 'nl', 'sv', 'no', 'da', 'fi', 'pl', 'cs', 'hu', 'ro', 'el', 'tr', 'ru', 'uk', 'he', 'ar', 'hi', 'ja', 'ko', 'zh']

export function LanguagePicker({ value, onChange }: { value: string[]; onChange: (value: string[]) => void }) {
  return (
    <div className="grid max-h-48 grid-cols-2 gap-2 overflow-y-auto rounded-md border border-gray-600 p-3 sm:grid-cols-3">
      {[...new Set([...CODES, ...value])].map((code) => (
        <Checkbox
          key={code}
          label={
            <>
              {languageName(code)} <span className="text-xs text-gray-500">{code}</span>
            </>
          }
          checked={value.includes(code)}
          onChange={(e) => onChange(e.target.checked ? [...value, code] : value.filter((c) => c !== code))}
        />
      ))}
    </div>
  )
}
