import type { User } from '../api'
import PageHeader from '../components/PageHeader'
import { SharedWithMe } from '../components/Places'
import YourDisks, { MyFiles } from '../components/YourDisks'
import { tr } from '../lib/i18n'

// Where the phone's Files begins: every place with files.
export default function Files({ user }: { user: User }) {
  return (
    <div>
      <PageHeader title={tr('Files')} />
      <div className="mx-auto max-w-5xl p-4 xl:max-w-none xl:px-6">
        <MyFiles user={user} />
        <SharedWithMe user={user} />
        <YourDisks user={user} />
      </div>
    </div>
  )
}
