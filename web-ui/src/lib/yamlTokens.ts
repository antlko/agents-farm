// A small YAML highlighter for the pipeline editor (spec 8.4). No dependency. It does not parse YAML: it colours what a
// person needs to tell apart: keys, strings, numbers, true/false, comments and the text of block scalars (`|` and `>`).
// The editor lays this text under a transparent textarea, so a wrong colour is only a wrong colour, never a wrong value.

export type TokenKind = 'key' | 'string' | 'number' | 'bool' | 'comment' | 'block' | 'punct' | 'plain'
export interface Token {
  kind: TokenKind
  text: string
}

const NUMBER = /^[-+]?(\d[\d_]*)(\.\d+)?([eE][-+]?\d+)?$|^0x[0-9a-fA-F]+$/
const BLOCK_HEADER = /^[|>][-+0-9]*\s*(#.*)?$/

function indentOf(line: string): number {
  let i = 0
  while (i < line.length && (line[i] === ' ' || line[i] === '\t')) i++
  return i
}

function isSpace(c: string | undefined): boolean {
  return c === ' ' || c === '\t' || c === '\r'
}

function classify(word: string): TokenKind {
  if (word === 'true' || word === 'false') return 'bool'
  if (NUMBER.test(word)) return 'number'
  return 'string'
}

/** The end (exclusive) of a quoted scalar that starts at `i`; the end of the line when it is not closed. */
function quotedEnd(line: string, i: number): number {
  const q = line[i]
  let j = i + 1
  while (j < line.length) {
    if (q === '"' && line[j] === '\\') j += 2
    else if (q === "'" && line[j] === "'" && line[j + 1] === "'") j += 2
    else if (line[j] === q) return j + 1
    else j++
  }
  return line.length
}

/** True when a ':' that ends a key stands at `i`: followed by a space or the end of the line. */
function colonAt(line: string, i: number): boolean {
  return line[i] === ':' && (i + 1 >= line.length || isSpace(line[i + 1]))
}

function push(out: Token[], kind: TokenKind, text: string) {
  if (text === '') return
  const last = out[out.length - 1]
  if (last && last.kind === kind) last.text += text
  else out.push({ kind, text })
}

/** Tokens of every line. `block` carries the state of an open block scalar from one line to the next. */
export function tokenize(src: string): Token[][] {
  const lines = src.split('\n')
  let block: number | null = null // column of the key that owns the open block scalar
  return lines.map((line) => {
    const out: Token[] = []
    if (block !== null) {
      if (line.trim() === '' || indentOf(line) > block) {
        push(out, 'block', line)
        return out
      }
      block = null
    }
    const indent = indentOf(line)
    push(out, 'plain', line.slice(0, indent))
    let i = indent
    let col = indent // column of the first key on the line, after any "- "
    let dashOnly = false
    while (line[i] === '-' && (i + 1 >= line.length || isSpace(line[i + 1]))) {
      push(out, 'punct', '-')
      i++
      const ws = i
      while (isSpace(line[i])) i++
      push(out, 'plain', line.slice(ws, i))
      col = i
      dashOnly = true
    }
    let depth = 0
    let keyOnLine: boolean = false
    while (i < line.length) {
      const c = line[i]!
      if (isSpace(c)) {
        const s = i
        while (isSpace(line[i])) i++
        push(out, 'plain', line.slice(s, i))
      } else if (c === '#' && (i === 0 || isSpace(line[i - 1]))) {
        push(out, 'comment', line.slice(i))
        i = line.length
      } else if (c === '"' || c === "'") {
        const e = quotedEnd(line, i)
        let k = e
        while (isSpace(line[k])) k++
        const isKey = colonAt(line, k)
        push(out, isKey ? 'key' : 'string', line.slice(i, e))
        keyOnLine ||= isKey
        i = e
      } else if (c === '{' || c === '[') {
        depth++
        push(out, 'punct', c)
        i++
      } else if (c === '}' || c === ']') {
        depth = Math.max(0, depth - 1)
        push(out, 'punct', c)
        i++
      } else if (c === ',' || colonAt(line, i)) {
        push(out, 'punct', c)
        i++
      } else if ((c === '|' || c === '>') && depth === 0 && BLOCK_HEADER.test(line.slice(i))) {
        const m = /^[|>][-+0-9]*/.exec(line.slice(i))!
        push(out, 'punct', m[0])
        i += m[0].length
        block = keyOnLine ? col : dashOnly ? indent : col
      } else {
        let j = i
        while (j < line.length) {
          const ch = line[j]!
          if (colonAt(line, j)) break
          if (ch === '#' && isSpace(line[j - 1])) break
          if (depth > 0 && (ch === ',' || ch === ']' || ch === '}')) break
          j++
        }
        let end = j
        while (end > i && isSpace(line[end - 1])) end--
        const word = line.slice(i, end)
        const key: boolean = colonAt(line, j) && !(depth === 0 && keyOnLine)
        push(out, key ? 'key' : classify(word), word)
        keyOnLine ||= key
        push(out, 'plain', line.slice(end, j))
        i = j
      }
    }
    return out
  })
}

/** Tokens of a markdown file with a YAML header between two `---` lines (the file of an agent): the header as YAML, the rest plain. */
export function tokenizeMd(src: string): Token[][] {
  const lines = src.split('\n')
  const fence = (l: string | undefined) => l !== undefined && l.trimEnd() === '---'
  const end = fence(lines[0]) ? lines.findIndex((l, i) => i > 0 && fence(l)) : -1
  const text = (l: string): Token[] => (l === '' ? [] : [{ kind: 'block', text: l }])
  if (end < 0) return lines.map(text)
  const rule = (l: string): Token[] => [{ kind: 'punct', text: l }]
  return [rule(lines[0]!), ...(end > 1 ? tokenize(lines.slice(1, end).join('\n')) : []), rule(lines[end]!), ...lines.slice(end + 1).map(text)]
}

/** Plain text of tokens; joining the lines with "\n" gives the source back. */
export const textOf = (tokens: Token[]): string => tokens.map((t) => t.text).join('')
