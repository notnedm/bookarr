import { useState, type FormEvent } from 'react'
import useSWR from 'swr'
import { api } from '../../api/client'
import type { EnvManaged } from '../../api/types'
import { useAction } from './useAction'

/** Editable copy of one settings section, saved with PUT. */
export function useSettings<T extends EnvManaged>(path: string, savedMessage = 'Settings saved') {
  const { data, error } = useSWR<T>(path)
  const [edits, setEdits] = useState<T>()
  const { busy, run } = useAction()
  const value = edits ?? data
  // "settings/media-management" → MEDIAMANAGEMENT
  const section = path.slice(path.indexOf('/') + 1).replaceAll('-', '').toUpperCase()
  const isEnvManaged = (field: keyof T & string) => !!data?.envManaged?.includes(field)

  return {
    value,
    /** The stored section, without unsaved edits. */
    saved: data,
    error: error as unknown,
    dirty: edits !== undefined,
    saving: !!busy,
    isEnvManaged,
    /** Name of the variable fixing field, if any. */
    envVar: (field: keyof T & string) => (isEnvManaged(field) ? `BOOKARR__${section}__${field.toUpperCase()}` : undefined),
    set: (patch: Partial<T>) => {
      if (value) setEdits({ ...value, ...patch })
    },
    save: async (event: FormEvent) => {
      event.preventDefault()
      if (value && (await run('save', () => api.put(path, { ...value, envManaged: undefined }), savedMessage))) setEdits(undefined)
    },
  }
}
