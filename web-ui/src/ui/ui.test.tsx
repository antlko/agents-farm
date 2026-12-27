// The parts of ui/ that have behaviour of their own: the help tip, a field with help and a warning, the dialog.
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { vi } from 'vitest'
import { help } from '../help'
import { CardHeader, Dialog, Field, HelpTip, PageTitle } from '.'

const slots = () => screen.getByRole('button', { name: 'Help: Slots' })
const bubble = () => screen.queryByRole('dialog', { name: 'Slots' })

describe('HelpTip', () => {
  it('a click opens it with the text and a link to the FAQ in a new tab; a second click closes it', async () => {
    const user = userEvent.setup()
    render(<HelpTip id="step.slots" />)
    expect(slots()).toHaveAttribute('aria-expanded', 'false')
    await user.click(slots())
    expect(slots()).toHaveAttribute('aria-expanded', 'true')
    expect(bubble()).toHaveAttribute('id', slots().getAttribute('aria-controls')!)
    expect(bubble()).toHaveTextContent(help['step.slots'].text)
    const more = within(bubble()!).getByRole('link', { name: /Read more/ })
    expect(more).toHaveAttribute('href', '/faq#slots')
    expect(more).toHaveAttribute('target', '_blank')
    await user.click(slots())
    expect(bubble()).not.toBeInTheDocument()
  })

  it.each(['{Enter}', ' '])('the keyboard opens it with "%s", Escape closes it and the focus is on the button', async (key) => {
    const user = userEvent.setup()
    render(<HelpTip id="step.slots" />)
    await user.tab()
    expect(slots()).toHaveFocus()
    await user.keyboard(key)
    expect(bubble()).toBeInTheDocument()
    await user.tab() // the link of the bubble comes next: there is no focus trap
    expect(within(bubble()!).getByRole('link')).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(bubble()).not.toBeInTheDocument()
    expect(slots()).toHaveFocus()
  })

  it('Tab out of it closes it, and so does a click somewhere else; a click on its text does not', async () => {
    const user = userEvent.setup()
    render(
      <>
        <HelpTip id="step.slots" />
        <button type="button">After</button>
        <p>Outside</p>
      </>,
    )
    await user.click(slots())
    await user.click(screen.getByText(help['step.slots'].text))
    expect(bubble()).toBeInTheDocument()
    slots().focus()
    await user.tab()
    await user.tab()
    expect(screen.getByRole('button', { name: 'After' })).toHaveFocus()
    expect(bubble()).not.toBeInTheDocument()
    await user.click(slots())
    await user.click(screen.getByText('Outside'))
    expect(bubble()).not.toBeInTheDocument()
  })

  it('a touch opens it and it stays open', () => {
    render(<HelpTip id="step.slots" />)
    // what a browser sends for a tap: pointer events of type touch, then a click
    fireEvent.pointerEnter(slots(), { pointerType: 'touch' })
    fireEvent.touchStart(slots())
    fireEvent.pointerLeave(slots(), { pointerType: 'touch' })
    fireEvent.click(slots())
    expect(bubble()).toBeInTheDocument()
  })

  it('only one is open at a time, and scrolling the page closes it', async () => {
    const user = userEvent.setup()
    render(
      <>
        <HelpTip id="step.slots" />
        <HelpTip id="step.secrets" />
      </>,
    )
    await user.click(slots())
    // from the keyboard, so that no click outside closes the first one
    screen.getByRole('button', { name: 'Help: Secrets' }).focus()
    await user.keyboard('{Enter}')
    expect(screen.getAllByRole('dialog')).toHaveLength(1)
    expect(screen.getByRole('dialog', { name: 'Secrets' })).toBeInTheDocument()
    fireEvent.scroll(window)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  describe('with a mouse', () => {
    beforeEach(() => void vi.useFakeTimers())
    afterEach(() => void vi.useRealTimers())
    // fireEvent.pointerEnter does not reach React's handler of a parent: React listens to over and out
    const enter = (el: Element) => fireEvent.pointerOver(el, { pointerType: 'mouse' })
    const leave = (el: Element) => fireEvent.pointerOut(el, { pointerType: 'mouse', relatedTarget: document.body })
    const wait = (ms: number) => act(() => void vi.advanceTimersByTime(ms))

    it('opens after 300 ms and closes when the pointer leaves the button and the bubble', () => {
      render(<HelpTip id="step.slots" />)
      enter(slots())
      wait(290)
      expect(bubble()).not.toBeInTheDocument()
      wait(20)
      expect(bubble()).toBeInTheDocument()
      leave(slots())
      enter(bubble()!) // over the gap into the bubble in time
      wait(1000)
      expect(bubble()).toBeInTheDocument()
      leave(bubble()!)
      wait(1000)
      expect(bubble()).not.toBeInTheDocument()
    })

    it('a pointer that only passes opens nothing; a click keeps it open when the pointer leaves', () => {
      render(<HelpTip id="step.slots" />)
      enter(slots())
      wait(100)
      leave(slots())
      wait(1000)
      expect(bubble()).not.toBeInTheDocument()
      enter(slots())
      wait(400)
      fireEvent.click(slots()) // opened by resting on it: the click pins it, it does not close it
      leave(slots())
      wait(1000)
      expect(bubble()).toBeInTheDocument()
    })
  })

  it('inside a dialog Escape closes only the tip, the next Escape the dialog', async () => {
    const user = userEvent.setup()
    const onClose = vi.fn()
    render(
      <Dialog title="Settings" onClose={onClose}>
        <HelpTip id="step.slots" />
      </Dialog>,
    )
    await user.click(slots())
    await user.keyboard('{Escape}')
    expect(bubble()).not.toBeInTheDocument()
    expect(onClose).not.toHaveBeenCalled()
    await user.keyboard('{Escape}')
    expect(onClose).toHaveBeenCalledTimes(1)
  })
})

describe('help on a field, a card and a page', () => {
  it('stands after the label or the title and is not part of it', () => {
    render(
      <>
        <PageTitle title="Pipelines" help="pipelines.list" />
        <CardHeader title="YAML" help="pipeline.yaml" />
        <Field label="Slots" htmlFor="s" help="step.slots" warning="No connected worker has 6 slots." error="Use 1 to 64.">
          <input id="s" />
        </Field>
      </>,
    )
    expect(screen.getByRole('heading', { level: 1, name: 'Pipelines' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: 'YAML' })).toBeInTheDocument()
    expect(screen.getByLabelText('Slots')).toHaveAttribute('id', 's')
    expect(slots().closest('label')).toBeNull()
    expect(screen.getByText('No connected worker has 6 slots.')).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('Use 1 to 64.')
  })
})

describe('Dialog', () => {
  it('keeps the focus in its field when the page around it renders again', async () => {
    function Page() {
      const [n, setN] = useState(0)
      return (
        <>
          <button type="button" onClick={() => setN(n + 1)}>
            Refresh {n}
          </button>
          <Dialog title="Rename" onClose={() => {}} full extra={<span>Sonnet 5.6</span>}>
            <input aria-label="Name" />
          </Dialog>
        </>
      )
    }
    const user = userEvent.setup()
    render(<Page />)
    await user.type(screen.getByLabelText('Name'), 'ab')
    fireEvent.click(screen.getByText('Refresh 0'))
    await waitFor(() => expect(screen.getByText('Refresh 1')).toBeInTheDocument())
    expect(screen.getByLabelText('Name')).toHaveFocus()
    expect(screen.getByRole('dialog')).toHaveClass('dialog-full')
    expect(screen.getByText('Sonnet 5.6')).toBeInTheDocument()
  })
})
