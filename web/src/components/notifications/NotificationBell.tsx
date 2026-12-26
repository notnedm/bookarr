import { Popover, PopoverButton, PopoverPanel } from '@headlessui/react'
import { BellIcon } from '@heroicons/react/24/outline'
import { useNavigate } from 'react-router'
import { errorMessage } from '../../api/client'
import { markNotificationsRead, useNotifications, useUnreadCount } from '../../api/liveHooks'
import type { NotificationDTO } from '../../api/types'
import { Spinner } from '../ui/feedback'
import { formatRelativeTime } from '../ui/format'
import { useToast } from '../ui/Toast'

export function NotificationBell() {
  const unread = useUnreadCount()
  return (
    <Popover>
      <PopoverButton
        aria-label={unread ? `Notifications, ${unread} unread` : 'Notifications'}
        className="relative rounded-full p-1.5 text-gray-300 hover:text-white focus-visible:outline-2 focus-visible:outline-indigo-400"
      >
        <BellIcon className="size-6" />
        {unread > 0 && (
          <span className="absolute -top-0.5 -right-0.5 min-w-4 rounded-full bg-red-600 px-1 text-center text-[10px] leading-4 font-bold text-white">
            {unread > 99 ? '99+' : unread}
          </span>
        )}
      </PopoverButton>
      <PopoverPanel
        anchor="bottom end"
        transition
        className="z-50 flex w-[min(22rem,calc(100vw-2rem))] flex-col rounded-md bg-gray-700 shadow-2xl ring-1 ring-gray-600 transition [--anchor-gap:0.5rem] [--anchor-max-height:28rem] data-closed:scale-95 data-closed:opacity-0"
      >
        {({ close }) => <NotificationList unread={unread} close={close} />}
      </PopoverPanel>
    </Popover>
  )
}

/** Mounted only while the panel is open, so the list is fetched on demand. */
function NotificationList({ unread, close }: { unread: number; close: () => void }) {
  const { data, error } = useNotifications()
  const navigate = useNavigate()
  const toast = useToast()

  const markRead = (body: Parameters<typeof markNotificationsRead>[0]) =>
    void markNotificationsRead(body).catch((e: unknown) => toast.error(errorMessage(e)))

  function open({ id, link, read }: NotificationDTO) {
    if (!read) markRead({ ids: [id] })
    if (link) {
      close()
      void navigate(link)
    }
  }

  return (
    <>
      <div className="flex items-center justify-between border-b border-gray-600 px-4 py-2">
        <h2 className="text-sm font-semibold text-white">Notifications</h2>
        <button type="button" disabled={!unread} onClick={() => markRead({ all: true })} className="text-xs text-indigo-300 hover:underline disabled:text-gray-500 disabled:no-underline">
          Mark all read
        </button>
      </div>
      {!data ? (
        <div className="flex justify-center px-4 py-6 text-sm text-gray-400">{error ? errorMessage(error) : <Spinner />}</div>
      ) : data.results.length === 0 ? (
        <p className="px-4 py-6 text-center text-sm text-gray-400">No notifications yet.</p>
      ) : (
        <ul className="divide-y divide-gray-600">
          {data.results.map((notification) => (
            <li key={notification.id}>
              <button type="button" onClick={() => open(notification)} className="flex w-full items-start gap-2 px-4 py-3 text-left hover:bg-gray-600">
                <span aria-hidden className={`mt-1.5 size-2 shrink-0 rounded-full ${notification.read ? '' : 'bg-indigo-400'}`} />
                <span className="min-w-0 flex-1">
                  <span className={`block text-sm break-words ${notification.read ? 'text-gray-300' : 'font-semibold text-white'}`}>{notification.title}</span>
                  {notification.body && <span className="block text-xs break-words text-gray-400">{notification.body}</span>}
                  <span className="block text-xs text-gray-500">{formatRelativeTime(notification.createdAt)}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
