import { Task, Tasks } from '../../components/Listing'

// What an admin can put right in the library, each on its own page.
export default function TidyUp({ arrived }: { arrived: number }) {
  return (
    <Tasks>
      <Task to="/books?view=order" label="Put in order">
        {arrived ? `${arrived.toLocaleString()} new ${arrived === 1 ? 'book waits' : 'books wait'} to be put in the library` : 'Names and folders after one pattern, and a folder for new books'}
      </Task>
      <Task to="/books?view=duplicates" label="Books you have twice">
        The same file, or other copies and editions
      </Task>
      <Task to="/books?view=details" label="Details">
        Find what is missing online, and save it in the files
      </Task>
    </Tasks>
  )
}
