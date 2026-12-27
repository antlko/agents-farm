// A small YAML reader for the mock API: block and flow maps and lists, quoted and plain scalars, `|` and `>` blocks and
// comments, with the line of everything it reads. It knows what a pipeline or the header of an agent file needs, not all
// of YAML. The real server uses go.yaml.in/yaml/v3; the messages here are the ones that library gives.

export interface YScalar {
  kind: 'scalar'
  line: number
  /** the last line, 1-based */
  end: number
  text: string
  quoted: boolean
  /** an anchor or an alias, which the farm refuses */
  alias: boolean
}
export interface YEntry {
  key: string
  line: number
  value: YNode
}
export interface YMap {
  kind: 'map'
  line: number
  end: number
  flow: boolean
  entries: YEntry[]
}
export interface YSeq {
  kind: 'seq'
  line: number
  end: number
  flow: boolean
  items: YNode[]
  /** the line of each item's "- " */
  starts: number[]
}
export type YNode = YScalar | YMap | YSeq

export class YamlError extends Error {
  constructor(
    readonly line: number,
    message: string,
  ) {
    super(message)
  }
}

export type YTag = 'null' | 'bool' | 'int' | 'float' | 'str'
export function tagOf(s: YScalar): YTag {
  if (s.quoted) return 'str'
  if (/^(|~|null|Null|NULL)$/.test(s.text)) return 'null'
  if (/^(true|True|TRUE|false|False|FALSE)$/.test(s.text)) return 'bool'
  if (/^[-+]?(0|[1-9]\d*|0x[0-9a-fA-F]+|0o[0-7]+)$/.test(s.text)) return 'int'
  if (/^[-+]?(\d+\.\d*|\.\d+|\d+)([eE][-+]?\d+)?$/.test(s.text)) return 'float'
  return 'str'
}

const scalar = (line: number, text: string, quoted = false, end = line, alias = false): YScalar => ({ kind: 'scalar', line, end, text, quoted, alias })
const isDash = (t: string) => t === '-' || t.startsWith('- ')

class Parser {
  /** the lines; a "- " is replaced by spaces once its item is being read */
  private lines: string[]
  private pos = 0
  constructor(src: string) {
    this.lines = src.replace(/\r\n/g, '\n').split('\n')
  }

  document(): YNode | null {
    const first = this.lines.findIndex((l) => l.trim() !== '' && !l.trim().startsWith('#'))
    if (first >= 0 && /^---\s*$/.test(this.lines[first]!)) this.lines[first] = ''
    const extra = this.lines.findIndex((l) => /^---(\s|$)/.test(l))
    if (extra >= 0) throw new YamlError(extra + 1, 'more than one document')
    const node = this.block(0)
    const rest = this.peek()
    if (rest) throw new YamlError(rest.i + 1, 'did not find expected key')
    return node
  }

  /** the next line with something on it */
  private peek(): { i: number; indent: number; text: string } | null {
    while (this.pos < this.lines.length) {
      const l = this.lines[this.pos]!
      const indent = /^ */.exec(l)![0].length
      const text = l.slice(indent).trimEnd()
      if (text !== '' && !text.startsWith('#')) {
        if (text.startsWith('\t')) throw new YamlError(this.pos + 1, 'found character that cannot start any token')
        return { i: this.pos, indent, text }
      }
      this.pos++
    }
    return null
  }

  private block(min: number): YNode | null {
    const t = this.peek()
    if (!t || t.indent < min) return null
    if (isDash(t.text)) return this.seq(t.indent)
    if (this.key(t.i, t.indent)) return this.map(t.indent)
    return this.value(t.i, t.indent, min - 1)
  }

  /** the key that starts at a column, and where its value starts; null when the text is not "key: ..." */
  private key(i: number, col: number): { key: string; next: number } | null {
    const l = this.lines[i]!
    const c = l[col]
    if (c === '{' || c === '[') return null
    if (c === '"' || c === "'") {
      const q = this.quoted(i, col)
      if (q.i !== i) return null
      let j = q.col
      while (l[j] === ' ') j++
      return l[j] === ':' && (j + 1 >= l.length || /\s/.test(l[j + 1]!)) ? { key: q.text, next: j + 1 } : null
    }
    for (let j = col; j < l.length; j++) {
      if (l[j] === '#' && /\s/.test(l[j - 1] ?? '')) return null
      if (l[j] === ':' && (j + 1 >= l.length || /\s/.test(l[j + 1]!))) return { key: l.slice(col, j).trimEnd(), next: j + 1 }
    }
    return null
  }

  private map(indent: number): YMap {
    const out: YMap = { kind: 'map', line: this.pos + 1, end: this.pos + 1, flow: false, entries: [] }
    for (;;) {
      const t = this.peek()
      if (!t || t.indent < indent) break
      if (t.indent > indent || isDash(t.text)) throw new YamlError(t.i + 1, 'did not find expected key')
      const k = this.key(t.i, t.indent)
      if (!k) throw new YamlError(t.i + 1, "could not find expected ':'")
      const value = this.after(t.i, k.next, indent)
      out.entries.push({ key: k.key, line: t.i + 1, value })
      out.end = Math.max(t.i + 1, value.end)
    }
    return out
  }

  /** the value of a key: on its line, or in a deeper block below it */
  private after(i: number, col: number, indent: number): YNode {
    const l = this.lines[i]!
    let c = col
    while (/\s/.test(l[c] ?? '')) c++
    if (c < l.length && l[c] !== '#') return this.value(i, c, indent)
    this.pos = i + 1
    const n = this.peek()
    if (n && n.indent > indent) return this.block(indent + 1)!
    if (n && n.indent === indent && isDash(n.text)) return this.seq(indent)
    return scalar(i + 1, '')
  }

  private seq(indent: number): YSeq {
    const out: YSeq = { kind: 'seq', line: this.pos + 1, end: this.pos + 1, flow: false, items: [], starts: [] }
    for (;;) {
      const t = this.peek()
      if (!t || t.indent < indent || (t.indent === indent && !isDash(t.text))) break
      if (t.indent > indent) throw new YamlError(t.i + 1, "did not find expected '-' indicator")
      const rest = t.text.slice(1)
      const lead = /^\s*/.exec(rest)![0].length
      let item: YNode | null
      if (rest.trim() === '' || rest.trimStart().startsWith('#')) {
        this.pos = t.i + 1
        const n = this.peek()
        item = n && n.indent > indent ? this.block(indent + 1) : null
      } else {
        this.lines[t.i] = ' '.repeat(indent + 1 + lead) + rest.slice(lead)
        item = this.block(indent + 1)
      }
      const node = item ?? scalar(t.i + 1, '')
      out.items.push(node)
      out.starts.push(t.i + 1)
      out.end = Math.max(t.i + 1, node.end)
    }
    return out
  }

  /** a scalar or a flow collection that starts at a column; lines deeper than `indent` continue it */
  private value(i: number, col: number, indent: number): YNode {
    const l = this.lines[i]!
    const c = l[col]!
    if (c === '|' || c === '>') return this.literal(i, col, indent)
    if (c === '{' || c === '[' || c === '"' || c === "'") {
      const r = this.flow(i, col)
      const rest = this.lines[r.i]!.slice(r.col)
      if (rest.trim() !== '' && !/^\s+#/.test(rest)) throw new YamlError(r.i + 1, 'did not find expected key')
      this.pos = r.i + 1
      return r.node
    }
    if (/[@`%]/.test(c)) throw new YamlError(i + 1, 'found character that cannot start any token')
    let text = l.slice(col).replace(/\s+#.*$/, '').trimEnd()
    if (/:(\s|$)/.test(text)) throw new YamlError(i + 1, 'mapping values are not allowed in this context')
    this.pos = i + 1
    let end = i
    for (let n = this.peek(); n && n.indent > indent; n = this.peek()) {
      const more = n.text.replace(/\s+#.*$/, '')
      if (/:(\s|$)/.test(more)) throw new YamlError(n.i + 1, 'mapping values are not allowed in this context')
      text += ` ${more}`
      end = n.i
      this.pos = n.i + 1
    }
    return scalar(i + 1, text, false, end + 1, /^[&*]/.test(text))
  }

  private literal(i: number, col: number, indent: number): YScalar {
    const head = /^([|>])([-+]?)(\d?)([-+]?)\s*(#.*)?$/.exec(this.lines[i]!.slice(col).trimEnd())
    if (!head) throw new YamlError(i + 1, 'did not find expected comment or line break')
    const chomp = head[2] || head[4]
    let depth = head[3] ? Math.max(indent, 0) + Number(head[3]) : -1
    const body: string[] = []
    let end = i
    let j = i + 1
    for (; j < this.lines.length; j++) {
      const l = this.lines[j]!
      if (l.trim() === '') {
        body.push('')
        continue
      }
      const at = /^ */.exec(l)![0].length
      if (depth < 0) {
        if (at <= indent) break
        depth = at
      }
      if (at < depth) break
      body.push(l.slice(depth))
      end = j
    }
    this.pos = j
    while (body.length > 0 && body[body.length - 1] === '' && chomp !== '+') body.pop()
    let text = body.join('\n')
    if (head[1] === '>') text = text.replace(/([^\n])\n(?=[^\n ])/g, '$1 ').replace(/\n\n/g, '\n')
    if (chomp !== '-' && text !== '') text += '\n'
    return scalar(i + 1, text, true, end + 1)
  }

  // ---- flow style: a cursor over the text ----

  private skip(i: number, col: number): { i: number; col: number } {
    for (;;) {
      const l = this.lines[i]
      if (l === undefined) throw new YamlError(this.lines.length, "did not find expected ',' or '}'")
      while (/\s/.test(l[col] ?? '')) col++
      if (col < l.length && !(l[col] === '#' && (col === 0 || /\s/.test(l[col - 1]!)))) return { i, col }
      i++
      col = 0
    }
  }

  private quoted(i: number, col: number): { text: string; i: number; col: number } {
    const q = this.lines[i]![col]!
    const from = i
    let text = ''
    let c = col + 1
    for (;;) {
      const l = this.lines[i]
      if (l === undefined) throw new YamlError(from + 1, 'found unexpected end of stream')
      if (c >= l.length) {
        text = `${text.trimEnd()} `
        i++
        c = /^\s*/.exec(this.lines[i] ?? '')![0].length
        continue
      }
      const ch = l[c]!
      if (q === "'" && ch === "'" && l[c + 1] === "'") {
        text += "'"
        c += 2
      } else if (ch === q) return { text, i, col: c + 1 }
      else if (q === '"' && ch === '\\') {
        const e = l[c + 1] ?? ''
        const hex = { x: 2, u: 4, U: 8 }[e]
        if (hex) {
          text += String.fromCodePoint(parseInt(l.slice(c + 2, c + 2 + hex), 16) || 0)
          c += 2 + hex
        } else {
          const plain = { n: '\n', t: '\t', r: '\r', '0': '\0', '"': '"', '\\': '\\', '/': '/', ' ': ' ' }[e]
          if (plain === undefined) throw new YamlError(i + 1, 'found unknown escape character')
          text += plain
          c += 2
        }
      } else {
        text += ch
        c++
      }
    }
  }

  private flow(i: number, col: number): { node: YNode; i: number; col: number } {
    const c = this.lines[i]![col]!
    if (c === '"' || c === "'") {
      const q = this.quoted(i, col)
      return { node: scalar(i + 1, q.text, true, q.i + 1), i: q.i, col: q.col }
    }
    if (c !== '{' && c !== '[') {
      const l = this.lines[i]!
      let j = col
      while (j < l.length && !/[,\]}]/.test(l[j]!) && !(l[j] === ':' && (j + 1 >= l.length || /[\s,\]}]/.test(l[j + 1]!))) && !(l[j] === '#' && /\s/.test(l[j - 1]!))) j++
      const text = l.slice(col, j).trimEnd()
      return { node: scalar(i + 1, text, false, i + 1, /^[&*]/.test(text)), i, col: j }
    }
    const close = c === '{' ? '}' : ']'
    const map: YMap = { kind: 'map', line: i + 1, end: i + 1, flow: true, entries: [] }
    const seq: YSeq = { kind: 'seq', line: i + 1, end: i + 1, flow: true, items: [], starts: [] }
    let at = this.skip(i, col + 1)
    for (;;) {
      if (this.lines[at.i]![at.col] === close) break
      if (this.lines[at.i]![at.col] === ',') throw new YamlError(at.i + 1, `did not find expected node content`)
      const line = at.i + 1
      const first = this.flow(at.i, at.col)
      at = this.skip(first.i, first.col)
      if (c === '{') {
        const key = first.node.kind === 'scalar' ? first.node.text : ''
        let value: YNode = scalar(line, '')
        if (this.lines[at.i]![at.col] === ':') {
          at = this.skip(at.i, at.col + 1)
          if (!/[,}]/.test(this.lines[at.i]![at.col]!)) {
            const v = this.flow(at.i, at.col)
            value = v.node
            at = this.skip(v.i, v.col)
          }
        }
        map.entries.push({ key, line, value })
      } else {
        seq.items.push(first.node)
        seq.starts.push(line)
      }
      const sep = this.lines[at.i]![at.col]
      if (sep === ',') at = this.skip(at.i, at.col + 1)
      else if (sep !== close) throw new YamlError(at.i + 1, `did not find expected ',' or '${close}'`)
    }
    const node = c === '{' ? map : seq
    node.end = at.i + 1
    return { node, i: at.i, col: at.col + 1 }
  }
}

/** Reads one YAML document; null when there is nothing in it. Throws a YamlError with the line of the first problem. */
export const parseYaml = (src: string): YNode | null => new Parser(src).document()

/** A text as a scalar on one line: as it is when that reads back the same, else in double quotes. */
export function writeScalar(s: string, inFlow = false): string {
  const simple = /^[\p{L}\p{N}_./(]/u.test(s) && s === s.trim() && !/[\n\r\t]|: |:$| #/.test(s) && !(inFlow && /[,[\]{}]/.test(s))
  return simple && tagOf({ kind: 'scalar', line: 0, end: 0, text: s, quoted: false, alias: false }) === 'str' ? s : JSON.stringify(s)
}
