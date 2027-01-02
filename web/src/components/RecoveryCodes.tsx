import { Download } from 'lucide-react'
import { CopyButton } from './ShareDialog'
import { Button } from './ui'
import { tr } from '../lib/i18n'

// Recovery codes, as they are shown the one time Browsy has them.
export default function RecoveryCodes({ username, codes }: { username: string; codes: string[] }) {
  const text = [tr('Recovery codes for {username} on Browsy ({host})', { username, host: location.host }), tr('Each works once, with your password.'), '', ...codes, ''].join('\n')
  return (
    <div className="space-y-3">
      <ul className="grid gap-x-4 gap-y-1 rounded-control bg-ground p-3 font-mono text-side sm:grid-cols-2" aria-label={tr('Recovery codes')}>
        {codes.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
      <div className="flex flex-wrap gap-2">
        <CopyButton text={text} label={tr('Copy codes')} />
        <Button
          type="button"
          onClick={() => {
            const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }))
            const a = document.createElement('a')
            a.href = url
            a.download = `browsy-${username}.txt`
            a.click()
            setTimeout(() => URL.revokeObjectURL(url), 10_000)
          }}
        >
          <Download className="h-4 w-4" /> {tr('Save as a file')}
        </Button>
      </div>
    </div>
  )
}
