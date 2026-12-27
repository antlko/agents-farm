// The markdown renderer itself. Loaded lazily by Markdown.tsx; only a page that is loaded on demand itself (the FAQ)
// imports it directly.
// Safe by construction: react-markdown builds React elements (no innerHTML), raw HTML in the text is
// not rendered, and the default URL transform drops javascript: and similar links. Never add rehype-raw.
import { Children, isValidElement, type ReactElement } from 'react'
import ReactMarkdown, { type Components } from 'react-markdown'
import { Link } from 'react-router'
import remarkGfm from 'remark-gfm'
import { DIAGRAMS } from './Diagrams'

/** Only a screenshot of a task may be shown as an image. */
export const ARTIFACT_SRC = /^\/api\/tasks\/\d+\/artifacts\/[A-Za-z0-9._-]+$/

const heading = (tag: 'h3' | 'h4' | 'h5' | 'h6'): Components['h1'] => {
  const Tag = tag
  return ({ children }) => <Tag>{children}</Tag>
}

const components: Components = {
  // headings move down so agent text cannot break the outline of the page
  h1: heading('h3'),
  h2: heading('h4'),
  h3: heading('h5'),
  h4: heading('h6'),
  h5: heading('h6'),
  h6: heading('h6'),
  a: ({ href, children }) =>
    href ? (
      <a href={href} target="_blank" rel="noopener noreferrer">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
  img: ({ src, alt }) => {
    if (typeof src === 'string' && ARTIFACT_SRC.test(src)) return <img src={src} alt={alt ?? ''} loading="lazy" />
    // any other picture is a link, so nothing is fetched from another place without a click
    if (typeof src === 'string' && src)
      return (
        <a href={src} target="_blank" rel="noopener noreferrer">
          {alt || src}
        </a>
      )
    return <span>{alt ?? ''}</span>
  },
  table: ({ children }) => (
    <div className="md-scroll">
      <table>{children}</table>
    </div>
  ),
  pre: ({ children }) => <pre className="md-pre">{children}</pre>,
  input: ({ checked }) => <input type="checkbox" checked={!!checked} disabled readOnly aria-label={checked ? 'done' : 'not done'} />,
}

/** For the farm's own text: a link that starts with "/" or "#" opens in the app, any other one in a new tab. */
const appComponents: Components = {
  ...components,
  a: ({ href, children }) =>
    href && /^(#|\/(?!\/))/.test(href) ? (
      <Link to={href}>{children}</Link>
    ) : (
      <a href={href} target="_blank" rel="noopener noreferrer">
        {children}
      </a>
    ),
  // a block ```diagram with a known name is drawn; only here, never for text an agent wrote
  pre: ({ children }) => {
    const code = Children.toArray(children)[0]
    if (isValidElement(code)) {
      const { className, children: name } = (code as ReactElement<{ className?: string; children?: unknown }>).props
      const Draw = className === 'language-diagram' && typeof name === 'string' ? DIAGRAMS[name.trim()] : undefined
      if (Draw) return <Draw />
    }
    return <pre className="md-pre">{children}</pre>
  },
}

export default function MarkdownView({ text, className = '', appLinks = false }: { text: string; className?: string; appLinks?: boolean }) {
  return (
    <div className={`md ${className}`}>
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={appLinks ? appComponents : components}>
        {text}
      </ReactMarkdown>
    </div>
  )
}
