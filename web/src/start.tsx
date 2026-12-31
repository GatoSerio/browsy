import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { BrowserRouter } from 'react-router'
import { registerSW } from 'virtual:pwa-register'
import App from './App'
import { ApiError } from './api'
import Dock from './components/Dock'
import { DialogProvider } from './components/ui'
import { greetApp } from './lib/app'
import { applyMotion } from './lib/motion'
import { startMoving } from './lib/move'
import { applyTheme } from './lib/theme'

applyTheme()
applyMotion()
greetApp()
startMoving()

registerSW({ immediate: true })

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 10_000,
      retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2,
    },
  },
})

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <DialogProvider>
          <App />
          <Dock />
        </DialogProvider>
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
)
