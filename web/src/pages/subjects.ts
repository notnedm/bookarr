export const SUBJECTS = [
  'fantasy',
  'science_fiction',
  'mystery_and_detective_stories',
  'romance',
  'thriller',
  'biography',
  'history',
  'young_adult_fiction',
]

/** "science_fiction" -> "Science Fiction". */
export function subjectLabel(subject: string): string {
  return subject
    .split('_')
    .filter(Boolean)
    .map((word) => (word === 'and' ? '&' : word.charAt(0).toUpperCase() + word.slice(1)))
    .join(' ')
}

/**
 * The Open Library subject key of a genre name: lowercase, punctuation it
 * drops removed, spaces as underscores ("Comics & Graphic Novels" ->
 * "comics__graphic_novels").
 */
export function subjectSlug(genre: string): string {
  return genre
    .trim()
    .toLowerCase()
    .replace(/[,&/\\"?#%]/g, '')
    .replace(/\s/g, '_')
}
