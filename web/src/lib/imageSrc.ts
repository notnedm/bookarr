import { apiUrl } from '../api/client'

/** Routes third-party images through the server's caching proxy; anything else passes through. */
export function imageSrc(url: string): string
export function imageSrc(url: string | undefined): string | undefined
export function imageSrc(url: string | undefined): string | undefined {
  return url && /^https?:\/\//i.test(url) ? apiUrl(`img?u=${encodeURIComponent(url)}`) : url
}
