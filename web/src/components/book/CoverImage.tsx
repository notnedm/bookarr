import { useState } from 'react'
import { imageSrc } from '../../lib/imageSrc'

interface CoverImageProps {
  src?: string
  title: string
  className?: string
}

/** Fills its parent; shows a titled gradient when there is no usable cover. */
export function CoverImage({ src, title, className = '' }: CoverImageProps) {
  const [failedSrc, setFailedSrc] = useState<string>()
  if (!src || src === failedSrc) {
    return (
      <div className={`flex size-full items-center justify-center bg-gradient-to-br from-indigo-900 via-gray-800 to-purple-900 p-2 text-center ${className}`}>
        <span className="line-clamp-5 text-xs font-semibold break-words text-gray-300">{title}</span>
      </div>
    )
  }
  return (
    <img
      src={imageSrc(src)}
      alt={title}
      loading="lazy"
      decoding="async"
      onError={() => setFailedSrc(src)}
      className={`size-full object-cover ${className}`}
    />
  )
}
