import { XMarkIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Badge } from '../ui/Badge'
import { TextInput } from '../ui/form'

interface TagInputProps {
  id: string
  value: string[]
  onChange: (value: string[]) => void
  placeholder?: string
  disabled?: boolean
}

/** Chip list of free-text labels; Enter, comma or leaving the field adds one. */
export function TagInput({ id, value, onChange, placeholder, disabled }: TagInputProps) {
  const [text, setText] = useState('')

  function add() {
    const tag = text.trim()
    if (tag && !value.includes(tag)) onChange([...value, tag])
    setText('')
  }

  return (
    <div className="space-y-2">
      {value.length > 0 && (
        <ul className="flex flex-wrap gap-2">
          {value.map((tag) => (
            <li key={tag}>
              <Badge color="indigo">
                {tag}
                {!disabled && (
                  <button type="button" aria-label={`Remove tag ${tag}`} onClick={() => onChange(value.filter((t) => t !== tag))}>
                    <XMarkIcon className="size-3.5" />
                  </button>
                )}
              </Badge>
            </li>
          ))}
        </ul>
      )}
      <TextInput
        id={id}
        value={text}
        placeholder={placeholder}
        disabled={disabled}
        onChange={(e) => setText(e.target.value)}
        onBlur={add}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ',') {
            e.preventDefault()
            add()
          }
        }}
      />
    </div>
  )
}
