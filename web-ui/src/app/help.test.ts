// The help registry, and the rule that explanations go behind a "?" button: a visible hint of a field has at most 60
// characters. The files that may break it are listed in help/pipelines.ts, help/agents.ts and help/other.ts; the lists
// only get shorter.
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { help } from '../help'
import { agentsHelp, agentsHintsStay } from '../help/agents'
import { otherHelp, otherHintsStay } from '../help/other'
import { pipelinesHelp, pipelinesHintsStay } from '../help/pipelines'

const MAX_HINT = 60
const src = resolve(process.cwd(), 'src')

/** The text between the brackets that open at `i`, without them; quotes and templates may hold brackets. */
function balanced(code: string, i: number): string {
  let depth = 0
  let quote = ''
  for (let j = i; j < code.length; j++) {
    const c = code[j]!
    if (quote) {
      if (c === '\\') j++
      else if (c === quote) quote = ''
    } else if (c === '"' || c === "'" || c === '`') {
      // an apostrophe between letters is text of an element, not a quote
      if (!(c === "'" && /\w/.test(code[j - 1] ?? '') && /\w/.test(code[j + 1] ?? ''))) quote = c
    } else if (c === '{') depth++
    else if (c === '}' && --depth === 0) return code.slice(i + 1, j)
  }
  return code.slice(i + 1)
}

/** The longest piece of text a `hint=` of a <Field> can show: a string, or the text between tags. */
export function hintLengths(code: string): number[] {
  const out: number[] = []
  for (const m of code.matchAll(/<Field\b/g)) {
    const rest = code.slice(m.index)
    // up to the end of the opening tag, or the next field
    const next = rest.slice(1).search(/<Field\b|<\/Field>/)
    const tag = next < 0 ? rest : rest.slice(0, next + 1)
    const at = /\shint=/.exec(tag)
    if (!at) continue
    const start = at.index + at[0].length
    if (tag[start] === '"') out.push(tag.slice(start + 1, tag.indexOf('"', start + 1)).length)
    else if (tag[start] === '{') {
      const value = balanced(tag, start)
      const strings = [...value.matchAll(/'((?:\\.|[^'\\\n])*)'|"((?:\\.|[^"\\\n])*)"|`((?:\\.|[^`\\])*)`/g)].map((s) => (s[1] ?? s[2] ?? s[3] ?? '').length)
      // text of an element: all of it together, as the person reads it
      const text = /<[a-zA-Z>]/.test(value) ? value.replace(/<[^>]*>/g, '').replace(/\s+/g, ' ').trim().length : 0
      out.push(Math.max(0, text, ...strings))
    }
  }
  return out
}

const files = ['pages', 'components'].flatMap((d) => readdirSync(join(src, d)).filter((f) => f.endsWith('.tsx')).map((f) => `${d}/${f}`))
const long = files.filter((f) => hintLengths(readFileSync(join(src, f), 'utf8')).some((n) => n > MAX_HINT))
const allowed = [...pipelinesHintsStay, ...agentsHintsStay, ...otherHintsStay]

describe('visible hints', () => {
  it('are short, except in the listed files', () => {
    expect(long.filter((f) => !allowed.includes(f))).toEqual([])
  })
  it('the lists name each file once, and only files that exist', () => {
    expect(new Set(allowed).size).toBe(allowed.length)
    expect(allowed.filter((f) => !existsSync(join(src, f)) )).toEqual([])
  })
  it('the counter reads strings, templates, conditions and elements', () => {
    expect(hintLengths('<Field label="A" hint="12345">')).toEqual([5])
    expect(hintLengths('<Field label="A">x</Field><Field hint={a ? \'123\' : "1234567"} error={"not this one, it is long"}>')).toEqual([7])
    expect(hintLengths('<Field hint={`ab ${x}`}>')).toEqual([7])
    expect(hintLengths("<Field hint={<>It's <b>two</b> words {y}</>}>")).toEqual(['It\'s two words {y}'.length])
    expect(hintLengths('<Section hint="not a field, so it does not count at all here">')).toEqual([])
  })
})

describe('the help registry', () => {
  it('has every id once', () => {
    const ids = [pipelinesHelp, agentsHelp, otherHelp].flatMap((h) => Object.keys(h))
    expect(new Set(ids).size).toBe(ids.length)
    expect(Object.keys(help).sort()).toEqual([...ids].sort())
  })
  it('each entry has a name, at most 3 sentences and an anchor', () => {
    for (const [id, e] of Object.entries(help)) {
      expect(e.label.length, id).toBeGreaterThan(1)
      expect(e.faq, id).toMatch(/^[a-z][a-z0-9-]*$/)
      expect(e.text.split(/[.!?](?:\s|$)/).filter((s) => s.trim()).length, `${id} has more than 3 sentences`).toBeLessThanOrEqual(3)
    }
  })
})
