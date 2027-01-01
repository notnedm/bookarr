import { isUsenetKind, type DownloadClient, type Protocol } from '../../api/types'

/** The protocol of the releases a download client takes. */
export const clientProtocol = (kind: DownloadClient['kind']): Protocol => (kind === 'irc' ? 'irc' : isUsenetKind(kind) ? 'usenet' : 'torrent')
