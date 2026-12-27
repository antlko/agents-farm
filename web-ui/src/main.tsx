import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import './styles/tokens.css'
import './styles/base.css'
import './styles/components.css'
import './styles/pages.css'
import './styles/task.css'
import './styles/forms.css'
import './styles/yaml.css'
import './styles/agents.css'
import './styles/project.css'
import './styles/pipelines.css'
import { App } from './app/App'
import { ApiError } from './api/client'

async function start() {
  // The mock API exists only for `npm run dev:mock`. The condition is a build-time constant,
  // so the production bundle contains neither the branch nor the mock code.
  if (import.meta.env.MODE === 'mock') {
    const { installMock } = await import('./mock/install')
    // `?alerts=100` in the address you open first makes that many alerts
    installMock({ seed: 'demo', alerts: Number(new URLSearchParams(location.search).get('alerts')) || undefined })
  }
  const client = new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 5_000,
        refetchOnWindowFocus: true,
        retry: (count, err) => !(err instanceof ApiError && err.status >= 400 && err.status < 500) && count < 2,
      },
    },
  })
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <BrowserRouter>
          <App />
        </BrowserRouter>
      </QueryClientProvider>
    </StrictMode>,
  )
}
void start()
