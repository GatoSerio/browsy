import './index.css'
import { loadLanguage } from './lib/i18n'

// The words come first: text is looked up as the app's files are read, also
// outside components (lib/i18n.ts).
loadLanguage().then(() => import('./start'))
