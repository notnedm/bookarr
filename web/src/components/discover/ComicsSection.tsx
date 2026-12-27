import { Link } from 'react-router'
import { useBooks } from '../../api/hooks'
import { Slider } from '../book/Slider'
import { COMICS_TABS, comicsPath } from './comics'

export function ComicsSection() {
  const { data, error, isLoading } = useBooks('discover/comics?tab=graphic-novels&page=1&home=1')
  return (
    <div>
      <Slider title="Comics & graphic novels" href="/discover/comics" books={data?.results} isLoading={isLoading} error={error} />
      <ul className="flex flex-wrap gap-2">
        {COMICS_TABS.map((tab) => (
          <li key={tab.id}>
            <Link
              to={comicsPath(tab.id)}
              className="block rounded-full bg-gray-800 px-3 py-1 text-sm text-gray-300 ring-1 ring-gray-700 transition hover:bg-gray-700 hover:text-white focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none"
            >
              {tab.label}
            </Link>
          </li>
        ))}
      </ul>
    </div>
  )
}
