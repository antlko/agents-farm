import { render, screen } from '@testing-library/react'
import { Markdown } from '../components/Markdown'

describe('Markdown', () => {
  it('formats text, shifts headings down and opens links safely', async () => {
    render(<Markdown text={'# Title\n\n## Part\n\n- one\n- two\n\n[docs](https://example.com/x)'} />)
    expect(await screen.findByRole('heading', { level: 3, name: 'Title' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 4, name: 'Part' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 1 })).not.toBeInTheDocument()
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
    const a = screen.getByRole('link', { name: 'docs' })
    expect(a).toHaveAttribute('target', '_blank')
    expect(a.getAttribute('rel')).toContain('noopener')
    expect(a.getAttribute('rel')).toContain('noreferrer')
  })

  it('does not render raw HTML or scripts', async () => {
    const { container } = render(<Markdown text={'hello <script>window.__pwned = 1</script> <img src=x onerror="window.__pwned = 1"> <b>bold</b>'} />)
    await screen.findByText(/hello/)
    await new Promise((r) => setTimeout(r, 50))
    expect(container.querySelector('script')).toBeNull()
    expect(container.querySelector('img')).toBeNull()
    expect(container.querySelector('b')).toBeNull()
    expect((window as unknown as { __pwned?: number }).__pwned).toBeUndefined()
  })

  it('drops javascript: links', async () => {
    const { container } = render(<Markdown text={'[click](javascript:alert(1)) and [data](data:text/html;base64,AAAA)'} />)
    await screen.findByText(/click/)
    await new Promise((r) => setTimeout(r, 50))
    for (const a of container.querySelectorAll('a')) expect(a.getAttribute('href') ?? '').not.toMatch(/^(javascript|data):/i)
    expect(container.innerHTML).not.toMatch(/href="javascript:/i)
  })

  it('shows an image only from the artifacts of a task; any other image is a link', async () => {
    const { container } = render(<Markdown text={'![mine](/api/tasks/5/artifacts/9) ![tracker](https://evil.example/p.png) ![up](/api/tasks/5/../../admin)'} />)
    await screen.findByAltText('mine')
    expect(screen.getByAltText('mine')).toHaveAttribute('src', '/api/tasks/5/artifacts/9')
    expect(container.querySelectorAll('img')).toHaveLength(1)
    const link = screen.getByRole('link', { name: 'tracker' })
    expect(link).toHaveAttribute('href', 'https://evil.example/p.png')
    expect(link).toHaveAttribute('rel', expect.stringContaining('noopener'))
  })

  it('renders GFM tables and task lists', async () => {
    render(<Markdown text={'| a | b |\n|---|---|\n| 1 | 2 |\n\n- [x] done\n- [ ] open'} />)
    expect(await screen.findByRole('table')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'done' })).toBeChecked()
  })
})
