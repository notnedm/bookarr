export const CATEGORY_NAMES: Record<number, string> = { 3030: 'Audiobook', 7000: 'Books', 7020: 'Ebook', 7030: 'Comics' }

export const categoryColor = (category: number) => (category === 3030 ? 'purple' : 'sky')
