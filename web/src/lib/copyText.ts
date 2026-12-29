/** Copies value to the clipboard; throws if the browser refuses. */
export async function copyText(value: string): Promise<void> {
  // Browsers offer the Clipboard API only over HTTPS and on localhost.
  if (navigator.clipboard) return navigator.clipboard.writeText(value)
  const focused = document.activeElement
  const area = document.createElement('textarea')
  area.value = value
  area.readOnly = true // no on-screen keyboard on phones
  area.style.position = 'fixed'
  area.style.opacity = '0'
  document.body.append(area)
  area.select()
  const copied = document.execCommand('copy')
  area.remove()
  if (focused instanceof HTMLElement) focused.focus()
  if (!copied) throw new Error('copy refused')
}
