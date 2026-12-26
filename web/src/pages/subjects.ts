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
    .map((word) => (word === 'and' ? '&' : word.charAt(0).toUpperCase() + word.slice(1)))
    .join(' ')
}
