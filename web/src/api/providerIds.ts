import type { ProviderIDs, Work } from './types'

/** The provider ids of the record being looked at; unknown ones are not sent. */
export const providerIds = (work: Work): ProviderIDs => ({
  openLibraryId: work.openLibraryId,
  hardcoverId: work.hardcoverId,
  googleId: work.googleId,
  asin: work.audiobook?.asin,
})
