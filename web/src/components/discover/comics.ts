export const COMICS_TABS = [
  { id: 'graphic-novels', label: 'Graphic novels' },
  { id: 'manga', label: 'Manga' },
  { id: 'superheroes', label: 'Superheroes' },
  { id: 'dc', label: 'DC' },
  { id: 'marvel', label: 'Marvel' },
] as const

export const comicsPath = (tab: string) => `/discover/comics?tab=${tab}`
