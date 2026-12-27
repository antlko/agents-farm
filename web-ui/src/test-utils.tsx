import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { render } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { App } from './app/App'
import { installMock, type Installed } from './mock/install'
import type { MockOptions } from './mock/server'
import type { AgentInput } from './api/types'

export function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 } } })
}

/** Renders the whole app at `path` against the mock API. */
export function renderApp(path = '/', opts: MockOptions & { latencyMs?: number } = {}): Installed & { client: QueryClient } {
  const installed = installMock(opts)
  const client = makeClient()
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { ...installed, client }
}

export function renderWith(ui: ReactNode, path = '/') {
  const client = makeClient()
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>{ui}</MemoryRouter>
    </QueryClientProvider>,
  )
}

/** An AgentInput in which everything is inherited, with the values you name. */
export const agentInput = (over: Partial<AgentInput> = {}): AgentInput => ({
  title: '', kind: '', step_type: '', description: '', model: '', effort: '', codex_model: '', codex_effort: '', tools: [], files: '', receives: null, asks: '', instructions: '', ...over,
})

/** The text of a stylesheet: the test DOM does not paint (css: false in vite.config.ts), so style checks read the source. */
export const cssText = (name: string) => readFileSync(resolve(process.cwd(), 'src/styles', `${name}.css`), 'utf8')

/** The declarations of the first top-level (not indented, so not inside a media or container query) rule that lists `selector`. */
export function cssRule(css: string, selector: string): string {
  const lines = css.split('\n')
  let heads: string[] = []
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!
    if (/^[^\s@/}][^{]*,$/.test(line)) heads.push(line.replace(/,$/, '').trim())
    else if (/^[^\s@/}][^{]*\{$/.test(line)) {
      heads.push(line.replace(/\{$/, '').trim())
      let body = ''
      for (i++; i < lines.length && lines[i] !== '}'; i++) body += `${lines[i]}\n`
      if (heads.includes(selector)) return body
      heads = []
    } else heads = []
  }
  return ''
}
