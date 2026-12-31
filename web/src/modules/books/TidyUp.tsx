import { Heading, Task, Tasks } from '../../components/Listing'
import { tr, trc, trn } from '../../lib/i18n'

// What an admin can put right in the library, each on its own page.
export default function TidyUp({ arrived }: { arrived: number }) {
  return (
    <>
      <Heading back="/books">{tr('Tidy up')}</Heading>
      <div className="h-4" />
      <Tasks>
      <Task to="/books?view=order" label={tr('Put in order')}>
        {arrived ? trn(arrived, '{n} new book waits to be put in the library', '{n} new books wait to be put in the library') : tr('Names and folders after one pattern, and a folder for new books')}
      </Task>
      <Task to="/books?view=duplicates" label={tr('Books you have twice')}>
        {tr('The same file, or other copies and editions')}
      </Task>
      <Task to="/books?view=details" label={trc('books', 'Details')}>
        {tr('Find what is missing online, and save it in the files')}
      </Task>
      </Tasks>
    </>
  )
}
