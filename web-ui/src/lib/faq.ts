// The FAQ: src/faq/*.md, bundled as text. One "# Title" per file and sections "## Heading {#anchor}".

export interface FaqSection {
  /** the anchor: /faq#<id> */
  id: string
  title: string
  body: string
}
export interface FaqFile {
  file: string
  title: string
  sections: FaqSection[]
}

const SECTION = /^## (.+?)\s*\{#([a-z][a-z0-9-]*)\}\s*$/

/** Splits one file. Text before the first section is not shown; a "## " line without an anchor stays in its section. */
export function parseFaq(file: string, text: string): FaqFile {
  const out: FaqFile = { file, title: '', sections: [] }
  let fence = false
  let body: string[] = []
  const flush = () => {
    const last = out.sections[out.sections.length - 1]
    if (last) last.body = body.join('\n').trim()
    body = []
  }
  for (const line of text.replace(/\r\n/g, '\n').split('\n')) {
    if (/^\s*(```|~~~)/.test(line)) fence = !fence
    const m = fence ? null : SECTION.exec(line)
    if (m) {
      flush()
      out.sections.push({ id: m[2]!, title: m[1]!, body: '' })
    } else if (!fence && !out.title && line.startsWith('# ')) out.title = line.slice(2).trim()
    else body.push(line)
  }
  flush()
  return out
}

const sources = import.meta.glob<string>('../faq/*.md', { query: '?raw', import: 'default', eager: true })

/** Every file, in the order of its name. */
export const faq: FaqFile[] = Object.entries(sources)
  .sort(([a], [b]) => a.localeCompare(b))
  .map(([path, text]) => parseFaq(path.split('/').pop()!, text))

/** The sections in which every word of the query occurs in the title or the text; all of them for an empty query. */
export function searchFaq(files: FaqFile[], query: string): FaqFile[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return files
  const hit = (s: FaqSection) => {
    const text = `${s.title}\n${s.body}`.toLowerCase()
    return words.every((w) => text.includes(w))
  }
  return files.map((f) => ({ ...f, sections: f.sections.filter(hit) })).filter((f) => f.sections.length > 0)
}
