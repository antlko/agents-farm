import { render } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { DIAGRAMS } from '../components/Diagrams'
import MarkdownView from '../components/MarkdownView'
import { faq } from '../lib/faq'

const used = faq.flatMap((f) => f.sections.flatMap((s) => [...s.body.matchAll(/^```diagram\n(\S+)\n```$/gm)].map((m) => m[1]!)))

describe('FAQ diagrams', () => {
  it('uses only diagrams that exist, and each one is used', () => {
    expect(used.length).toBeGreaterThanOrEqual(7)
    for (const name of used) expect(Object.keys(DIAGRAMS)).toContain(name)
    for (const name of Object.keys(DIAGRAMS)) expect(used).toContain(name)
  })

  it.each(Object.entries(DIAGRAMS))('draws %s with a name and a description', (_name, Draw) => {
    const { container } = render(<Draw />)
    const svg = container.querySelector('svg')!
    expect(svg).toHaveAttribute('role', 'img')
    expect(svg.querySelector('title')?.textContent).toBeTruthy()
    expect(svg.querySelector('desc')?.textContent).toBeTruthy()
    expect(container.querySelector('.dg-head')?.textContent).toBeTruthy()
    expect(svg.querySelectorAll('text').length).toBeGreaterThan(2)
  })

  it('is drawn from the text of the farm', () => {
    const { container } = render(
      <MemoryRouter>
        <MarkdownView appLinks text={'before\n\n```diagram\nparts\n```\n\nafter'} />
      </MemoryRouter>,
    )
    expect(container.querySelector('svg[role="img"] title')?.textContent).toBe('The parts of the farm')
    expect(container.querySelector('pre')).toBeNull()
  })

  it('stays a plain code block in text an agent wrote', () => {
    const { container } = render(<MarkdownView text={'```diagram\nparts\n```'} />)
    expect(container.querySelector('svg')).toBeNull()
    expect(container.querySelector('pre code')?.textContent).toContain('parts')
  })

  it('shows an unknown name as a code block', () => {
    const { container } = render(
      <MemoryRouter>
        <MarkdownView appLinks text={'```diagram\nnope\n```'} />
      </MemoryRouter>,
    )
    expect(container.querySelector('svg')).toBeNull()
    expect(container.querySelector('pre')).not.toBeNull()
  })
})
