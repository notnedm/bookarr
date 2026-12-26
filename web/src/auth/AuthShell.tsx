import type { ReactNode } from 'react'

// Decorative backdrop: covers are not available before sign-in.
const TILES = ['from-indigo-700 to-gray-800', 'from-purple-700 to-indigo-900', 'from-sky-800 to-gray-900', 'from-gray-700 to-purple-900', 'from-indigo-500 to-purple-800']

/** Signed-out page shell: logo and content in a card over a blurred backdrop. */
export function AuthShell({ children }: { children: ReactNode }) {
  return (
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden p-4">
      <div aria-hidden className="absolute -inset-10 grid rotate-3 grid-cols-4 gap-4 opacity-30 blur-xl sm:grid-cols-8">
        {Array.from({ length: 32 }, (_, i) => (
          <div key={i} className={`aspect-[2/3] rounded-xl bg-gradient-to-br ${TILES[i % TILES.length]}`} />
        ))}
      </div>
      <div aria-hidden className="absolute inset-0 bg-gradient-to-b from-gray-900/60 to-gray-900" />
      <main className="relative w-full max-w-sm rounded-2xl bg-gray-800/50 p-8 text-center shadow-2xl ring-1 ring-gray-700 backdrop-blur-md">
        <img src="logo.svg" alt="Bookarr" className="mx-auto h-14" />
        {children}
      </main>
    </div>
  )
}
