import { memo, useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { Check, Link2, Search } from 'lucide-react'
import { anchorOf } from '../lib/anchor'
import { copyText } from '../lib/clipboard'
import { faq, searchFaq, type FaqFile, type FaqSection } from '../lib/faq'
import { plural } from '../lib/format'
import { useMedia } from '../lib/useMedia'
import { useSectionSpy } from '../lib/useSectionSpy'
import MarkdownView from '../components/MarkdownView'
import { Button, Card, CardHeader, Empty, PageTitle } from '../ui'

/** The text of a section never changes, so typing in the search does not read all of it as markdown again. */
const Body = memo(function Body({ text }: { text: string }) {
  return <MarkdownView text={text} appLinks />
})

function CopyLink({ section }: { section: FaqSection }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle')
  useEffect(() => {
    if (state === 'idle') return
    const t = setTimeout(() => setState('idle'), 2000)
    return () => clearTimeout(t)
  }, [state])
  const words = state === 'copied' ? 'Copied' : state === 'failed' ? 'Copy the address of the page instead' : ''
  return (
    <>
      <button
        type="button"
        className="icon-button faq-copy"
        aria-label={`Copy link to ${section.title}`}
        title="Copy link"
        onClick={() => void copyText(`${window.location.origin}/faq#${section.id}`).then((ok) => setState(ok ? 'copied' : 'failed'))}
      >
        {state === 'copied' ? <Check size={15} aria-hidden="true" /> : <Link2 size={15} aria-hidden="true" />}
      </button>
      <span className="sub" role="status">
        {words}
      </span>
    </>
  )
}

function Contents({ files, current }: { files: FaqFile[]; current: string }) {
  const list = useRef<HTMLUListElement>(null)
  // the marked entry is kept in view inside the list; the page itself does not move
  useEffect(() => {
    const box = list.current?.parentElement
    const link = list.current?.querySelector<HTMLElement>('a[aria-current]')
    if (!box || !link) return
    const at = link.getBoundingClientRect()
    const view = box.getBoundingClientRect()
    if (at.top < view.top || at.bottom > view.bottom) box.scrollTop += at.top - view.top - view.height / 3
  }, [current])
  return (
    <ul className="faq-contents" ref={list}>
      {files.map((f) => (
        <li key={f.file}>
          <span className="strong">{f.title}</span>
          <ul>
            {f.sections.map((s) => (
              <li key={s.id}>
                <Link to={`#${s.id}`} aria-current={s.id === current ? 'true' : undefined}>
                  {s.title}
                </Link>
              </li>
            ))}
          </ul>
        </li>
      ))}
    </ul>
  )
}

/** `/faq#<anchor>`: what the farm does, how its parts work together, and every limit. The text is in src/faq. */
export function FaqPage() {
  const { hash, key } = useLocation()
  const target = anchorOf(hash)
  const [query, setQuery] = useState('')
  const wide = useMedia('(min-width: 900px)')
  const folded = useRef<HTMLDetailsElement>(null)
  const files = searchFaq(faq, query)
  const count = files.reduce((n, f) => n + f.sections.length, 0)
  const reading = useSectionSpy(files.flatMap((f) => f.sections.map((s) => s.id)), target)

  // a link to a section the search has hidden shows everything again
  const [lastKey, setLastKey] = useState(key)
  if (lastKey !== key) {
    setLastKey(key)
    if (query && !files.some((f) => f.sections.some((s) => s.id === target))) setQuery('')
  }
  useEffect(() => {
    if (!target) return
    if (folded.current) folded.current.open = false
    const heading = document.getElementById(target)
    heading?.scrollIntoView?.({ block: 'start' })
    heading?.focus({ preventScroll: true })
  }, [target, key])

  return (
    <>
      <PageTitle title="FAQ" />
      <div className="faq">
        <div className="faq-side">
          <label className="search">
            <Search size={15} aria-hidden="true" />
            <input type="search" placeholder="Search the FAQ" aria-label="Search the FAQ" value={query} onChange={(e) => setQuery(e.target.value)} />
          </label>
          <p className="sub" role="status">
            {query.trim() === '' ? '' : count > 0 ? plural(count, 'section') : `Nothing found for '${query.trim()}'.`}
          </p>
          {count > 0 &&
            (wide ? (
              <nav aria-label="Contents">
                <Contents files={files} current={reading} />
              </nav>
            ) : (
              <details className="fold" ref={folded}>
                {/* folded, the list cannot show the mark, so the line above it names the section */}
                <summary>
                  Contents
                  <span className="sub"> · {files.flatMap((f) => f.sections).find((s) => s.id === reading)?.title}</span>
                </summary>
                <nav aria-label="Contents">
                  <Contents files={files} current={reading} />
                </nav>
              </details>
            ))}
        </div>
        <div className="faq-main stack-cards">
          {count === 0 && (
            <Card>
              <Empty title="No section has all of these words." action={<Button onClick={() => setQuery('')}>Show all sections</Button>} />
            </Card>
          )}
          {files.map((f) => (
            <Card key={f.file}>
              <CardHeader title={f.title} />
              {f.sections.map((s) => (
                <section key={s.id} className="faq-section" aria-labelledby={s.id}>
                  <div className="faq-head">
                    <h3 id={s.id} tabIndex={-1}>
                      {s.title}
                    </h3>
                    <CopyLink section={s} />
                  </div>
                  <Body text={s.body} />
                </section>
              ))}
            </Card>
          ))}
        </div>
      </div>
    </>
  )
}
