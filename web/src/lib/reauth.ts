import { api, ApiError } from '../api'
import { useDialogs } from '../components/ui'
import { tr } from './i18n'

// Adding a way to log in (passkey, app password, authenticator, an app)
// needs the password given in the last few minutes. useConfirmed wraps such
// a call: if the server asks, it prompts for the password, confirms it and
// tries again. Cancelling throws an AbortError (see lib/webauthn cancelled).
export function useConfirmed() {
  const dialogs = useDialogs()
  return async function confirmed<T>(fn: () => Promise<T>): Promise<T> {
    try {
      return await fn()
    } catch (e) {
      if (!(e instanceof ApiError && e.data.reauth)) throw e
    }
    let message = tr('For your security, enter your password to continue.')
    for (;;) {
      const pw = await dialogs.prompt({ title: tr('Confirm it’s you'), message, label: tr('Password'), password: true, confirm: tr('Continue') })
      if (pw === null) throw new DOMException(tr('Cancelled'), 'AbortError')
      try {
        await api.confirmPassword(pw)
        break
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 400)) throw e
        message = tr('That password is wrong. Try again.')
      }
    }
    return fn()
  }
}
