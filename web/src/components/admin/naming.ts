/** Client-side preview of the server's naming templates. */

const SAMPLE: Record<string, string> = {
  'Author Name': 'Brandon Sanderson',
  'Author SortName': 'Sanderson, Brandon',
  'Book Title': 'The Way of Kings',
  'Book TitleThe': 'Way of Kings, The',
  'Release Year': '2010',
  Series: 'The Stormlight Archive',
  'Series Position': '1',
  Narrator: 'Michael Kramer',
}

export const NAMING_TOKENS = [...Object.keys(SAMPLE).map((t) => `{${t}}`), '{Format}', '{ - Part 00}']

/** part is the 1-based index of a multi-file book, undefined for single files. */
export function previewName(template: string, format: string, part?: number): string {
  return template.replace(/\{([^{}]*)\}/g, (token, name: string) => {
    const index = /^(.*?Part )(0+)$/.exec(name)
    if (index) return part === undefined ? '' : index[1] + String(part).padStart(index[2].length, '0')
    if (name === 'Format') return format.toUpperCase()
    return SAMPLE[name] ?? token
  })
}
