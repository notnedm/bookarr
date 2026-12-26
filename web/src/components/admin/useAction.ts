import { useState } from 'react'
import { errorMessage } from '../../api/client'
import { revalidateAll } from '../../api/hooks'
import { useToast } from '../ui/Toast'

/**
 * Runs mutations with toasts. `busy` is the key of the running action.
 * Every query is revalidated afterwards unless `revalidate` is false.
 */
export function useAction() {
  const toast = useToast()
  const [busy, setBusy] = useState<string>()

  async function run(key: string, call: () => Promise<unknown>, success?: string, revalidate = true): Promise<boolean> {
    setBusy(key)
    let ok = true
    try {
      await call()
      if (success) toast.success(success)
    } catch (e) {
      toast.error(errorMessage(e))
      ok = false
    }
    if (revalidate) await revalidateAll()
    setBusy(undefined)
    return ok
  }

  return { busy, run }
}
