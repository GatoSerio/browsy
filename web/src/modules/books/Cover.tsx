import { useState } from 'react'
import { Bookmark, BookOpen, Check, Headphones } from 'lucide-react'
import { cx } from '../../components/ui'
import { chosenCover, currentFile, fileCover, isAudio, leftOf, type Book } from './api'

// A book's cover, from its best file that has one; without any, its title.
// `plain` is without what it says about the book: where it is small.
export function Cover({ book, large, plain }: { book: Book; large?: boolean; plain?: boolean }) {
  const [skip, setSkip] = useState(0)
  // The picture chosen for it, then its files' own.
  const n = skip - (book.cover ? 1 : 0)
  const f = book.files[n]
  const src = n < 0 ? chosenCover(book) : f && fileCover(f, large)
  const audio = book.files.some(isAudio)
  const text = book.files.some((x) => !isAudio(x))
  const now = currentFile(book)
  const finished = !now && book.files.some((x) => x.place?.finished)
  const want = book.want && !now && !finished
  return (
    <span data-fly={`book:${book.id}`} className={cx('relative flex aspect-[2/3] w-full items-end justify-center overflow-hidden rounded-mark', plain ? 'bg-lift' : 'bg-raised')}>
      {src ? (
        <img
          key={src}
          src={src}
          alt=""
          loading="lazy"
          decoding="async"
          onError={() => setSkip(skip + 1)}
          // Out of the flow: only then does Safari keep max-h-full in a box whose
          // height comes from its aspect ratio. Else tall covers are cut.
          className="absolute inset-x-0 bottom-0 max-h-full w-full rounded-mark object-contain"
        />
      ) : plain ? (
        <BookOpen aria-hidden className="h-5 w-5 self-center text-faint" />
      ) : (
        <span aria-hidden className="line-clamp-6 self-center p-3 text-center font-serif text-read text-soft">
          {book.title}
        </span>
      )}
      {now && !plain && (
        <span className="absolute inset-x-0 bottom-0 h-1 bg-black/70" role="img" aria-label={leftOf(now)}>
          <span className="block h-full bg-accent" style={{ width: `${Math.max(2, now.place!.progress * 100)}%` }} />
        </span>
      )}
      <span className={cx('absolute right-1.5 bottom-2 flex gap-1', plain && 'hidden')}>
        {want && (
          <span title="To read" className="keep-dark rounded-mark bg-black/70 p-1 text-white">
            <Bookmark className="h-3.5 w-3.5 fill-current" aria-label="To read" />
          </span>
        )}
        {finished && (
          <span title="Finished" className="keep-dark rounded-mark bg-black/70 p-1 text-white">
            <Check className="h-3.5 w-3.5" aria-label="Finished" />
          </span>
        )}
        {audio && (
          <span title="Audiobook" className="keep-dark rounded-mark bg-black/70 p-1 text-white">
            <Headphones className="h-3.5 w-3.5" aria-label="Audiobook" />
          </span>
        )}
        {audio && text && (
          <span title="Also to read" className="keep-dark rounded-mark bg-black/70 p-1 text-white">
            <BookOpen className="h-3.5 w-3.5" aria-label="Also to read" />
          </span>
        )}
      </span>
    </span>
  )
}
