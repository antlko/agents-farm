import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { FoldedText } from '../components/FoldedText'
import { WorkTime } from '../components/TasksCard'
import { renderApp } from '../test-utils'
import type { TaskRow } from '../api/types'

/** The test DOM has no layout: the heights of a folded text are set here, and a resize is told to the observers by hand. */
function layout() {
  let cutAt = 160
  const watchers = new Set<() => void>()
  const heights = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockImplementation(function (this: HTMLElement) {
    return this.classList.contains('folded') ? 400 : 0
  })
  const client = vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(function (this: HTMLElement) {
    return this.classList.contains('folded') ? (this.classList.contains('is-open') ? 400 : cutAt) : 0
  })
  vi.stubGlobal('ResizeObserver', class { constructor(cb: () => void) { watchers.add(cb) } observe() {} unobserve() {} disconnect() {} })
  return {
    /** the element is as tall as its text, or cut at `px` */
    cut: (px: number) => { cutAt = px; act(() => watchers.forEach((w) => w())) },
    restore: () => { heights.mockRestore(); client.mockRestore(); vi.unstubAllGlobals() },
  }
}

describe('A long text that is folded', () => {
  let l: ReturnType<typeof layout>
  beforeEach(() => { l = layout() })
  afterEach(() => l.restore())

  it('shows Show more only when the text really is cut, and opens and closes it', async () => {
    const user = userEvent.setup()
    render(<FoldedText text={'line\n'.repeat(30)} />)
    const button = screen.getByRole('button', { name: 'Show more' })
    expect(button).toHaveAttribute('aria-expanded', 'false')
    const text = document.querySelector('.folded') as HTMLElement
    expect(button).toHaveAttribute('aria-controls', text.id)
    expect(text.style.getPropertyValue('--fold-lines')).toBe('8')
    await user.click(button)
    expect(screen.getByRole('button', { name: 'Show less' })).toHaveAttribute('aria-expanded', 'true')
    expect(text).toHaveClass('is-open')
    await user.click(screen.getByRole('button', { name: 'Show less' }))
    expect(screen.getByRole('button', { name: 'Show more' })).toBeInTheDocument()
  })

  it('has no button for a text that fits, and gets one when the window gets narrower', () => {
    l.cut(400) // as tall as its text
    render(<FoldedText text="short" />)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    l.cut(160) // a phone: the same text takes more lines than are shown
    expect(screen.getByRole('button', { name: 'Show more' })).toBeInTheDocument()
    l.cut(400)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('folds What to change and Done when on the page of a task, and lists the messages added on retry', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/145?tab=details')
    const fold = await screen.findAllByRole('button', { name: 'Show more' })
    expect(fold).toHaveLength(2) // the description and the criteria are both long
    expect(screen.getByText('What to change').nextElementSibling).toContainElement(fold[0]!)
    await user.click(fold[0]!)
    expect(screen.getAllByRole('button', { name: 'Show more' })).toHaveLength(1)
    expect(screen.queryByText('Added on retry')).not.toBeInTheDocument() // none on this task
  })

  it('lists what was added on retry, with its time', async () => {
    renderApp('/tasks/144?tab=details')
    const title = await screen.findByText('Added on retry')
    expect(within(title.nextElementSibling as HTMLElement).getByText('Also cover the case where the rates service is down.')).toBeInTheDocument()
  })
})

describe('The column Started', () => {
  const row = (over: Partial<TaskRow>) => ({ status: 'running', run_time_s: 840, started_at: '2026-12-31T10:00:00Z', ...over }) as TaskRow

  it('says when the task started and how long it worked, and "Not started" for one that did not', async () => {
    renderApp('/')
    const header = await screen.findByRole('columnheader', { name: /Started/ })
    expect(within(header).getByRole('button', { name: 'Help: Started' })).toBeInTheDocument()
    const cell = (await screen.findByText('Card spending limits')).closest('tr')!.querySelector('td[data-label="Started"]') as HTMLElement
    expect(cell.querySelector('span[title]')!.textContent).toMatch(/ ago$/)
    expect(cell.querySelector('span[title]')!.getAttribute('title')).toMatch(/\b20\d{2}\b/)
    expect(cell.querySelector('.work-time')!.textContent).toMatch(/min|h/)
    const queued = screen.getByText('Gamepad rumble setting').closest('tr')!.querySelector('td[data-label="Started"]')!
    expect(queued).toHaveTextContent('Not started')
  })

  it('goes on counting while the task runs: the server value plus the time since the reply', () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
    try {
      vi.setSystemTime(new Date('2026-12-31T12:00:00Z'))
      render(<WorkTime task={row({})} receivedAt={Date.now()} />)
      expect(screen.getByText('worked 14 min')).toBeInTheDocument()
      act(() => { vi.advanceTimersByTime(60_000) })
      expect(screen.getByText('worked 15 min')).toBeInTheDocument()
      act(() => { vi.advanceTimersByTime(3_600_000) })
      expect(screen.getByText('worked 1 h 15 min')).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('does not count on for a task that waits, and shows nothing for no time at all', () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
    try {
      vi.setSystemTime(new Date('2026-12-31T12:00:00Z'))
      const { container } = render(<WorkTime task={row({ status: 'needs_human' })} receivedAt={Date.now()} />)
      act(() => { vi.advanceTimersByTime(600_000) })
      expect(container).toHaveTextContent('14 min')
      const none = render(<WorkTime task={row({ status: 'queued', run_time_s: 0 })} receivedAt={Date.now()} />)
      expect(none.container).toBeEmptyDOMElement()
    } finally {
      vi.useRealTimers()
    }
  })
})
