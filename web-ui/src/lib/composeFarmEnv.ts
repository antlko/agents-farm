// Reading and editing the Compose text of a started service by its indentation, like composeSecrets.ts.
// The text stays the only source of truth: the helpers here change only the x-farm-env of one service and leave
// every other line (comments, blank lines, other keys) as it was. What cannot be changed with certainty is
// refused (ok: false) and the caller shows a snippet to paste instead. The server (backend/internal/compose) is the judge.

export interface FarmVar {
  name: string
  value: string
}

export interface ServiceInfo {
  name: string
  image: string
  /** the variables of environment (the service itself), when written as a block */
  environment: FarmVar[]
  /** the variables of x-farm-env, when written as a block */
  farmEnv: FarmVar[]
  /** x-farm-env has at least one variable (also when it is written in a form this file cannot read) */
  hasFarmEnv: boolean
}

export type EditResult = { ok: true; text: string } | { ok: false; reason: string }

const CONTENT = (l: string) => l.trim() !== '' && !l.trim().startsWith('#')
const indentOf = (l: string) => l.length - l.trimStart().length
const KEY = /^(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_.-]+))\s*:(?:\s+(.*))?$/
const MAP_ENTRY = /^([A-Za-z_][A-Za-z0-9_.]*)\s*:(?:\s+(.*))?$/
const LIST_ENTRY = /^-\s+(?:"([^"]*)"|'([^']*)'|(.*?))\s*$/

/** A value as it is written: quotes taken off, a trailing comment cut. */
function unwrap(raw: string): string {
  const v = raw.trim()
  const q = /^(["'])(.*?)\1(?:\s+#.*)?$/.exec(v)
  if (q) return q[2]!.replace(/\\(["\\])/g, '$1')
  return v.replace(/\s+#.*$/, '')
}

/** A value ready for a line of the text: plain when YAML reads it back as the same text, else in double quotes. */
export function yamlValue(v: string): string {
  if (/^[A-Za-z0-9$][A-Za-z0-9_./:@${}?&=%+,~-]*$/.test(v) && !/:$/.test(v) && !/:\s/.test(v) && !/^\$[^{$]/.test(v) && !/^(true|false|null|yes|no|on|off|~)$/i.test(v)) return v
  return '"' + v.replace(/\\/g, '\\\\').replace(/"/g, '\\"') + '"'
}

interface Located {
  lines: string[]
  eol: string
  /** service line, and the lines of its body */
  head: number
  end: number
  /** the last line of the body with content */
  last: number
  childIndent: number
  unit: number
}

function split(text: string): { lines: string[]; eol: string } {
  const eol = text.includes('\r\n') ? '\r\n' : '\n'
  return { lines: text.split(/\r?\n/), eol }
}

/** The services of the text: line of each, and where its body ends. null when the text is not in a form this file reads. */
function scan(lines: string[]): { name: string; head: number; end: number; last: number; rest: string; sIndent: number }[] | null {
  if (lines.some((l) => /^\s*\t/.test(l))) return null
  const start = lines.findIndex((l) => /^services\s*:\s*(#.*)?$/.test(l))
  if (start < 0) return null
  let stop = lines.length
  for (let i = start + 1; i < lines.length; i++) {
    if (CONTENT(lines[i]!) && indentOf(lines[i]!) === 0) {
      stop = i
      break
    }
  }
  const first = lines.findIndex((l, i) => i > start && i < stop && CONTENT(l))
  if (first < 0) return null
  const sIndent = indentOf(lines[first]!)
  const heads: { name: string; head: number; rest: string }[] = []
  for (let i = start + 1; i < stop; i++) {
    const l = lines[i]!
    if (!CONTENT(l) || indentOf(l) !== sIndent) continue
    const m = KEY.exec(l.trim())
    if (!m) return null
    heads.push({ name: m[1] ?? m[2] ?? m[3]!, head: i, rest: (m[4] ?? '').replace(/\s*#.*$/, '').trim() })
  }
  return heads.map((h, k) => {
    const end = k + 1 < heads.length ? heads[k + 1]!.head : stop
    let last = h.head
    for (let i = h.head + 1; i < end; i++) if (CONTENT(lines[i]!) && indentOf(lines[i]!) > sIndent) last = i
    return { ...h, end, last, sIndent }
  })
}

/** The entries of a block under lines[head] (a key at childIndent): ok is false when a line is not a plain entry. */
function block(lines: string[], head: number, end: number, childIndent: number) {
  const entries: { idx: number; indent: number; name: string; raw: string; list: boolean }[] = []
  let ok = true
  let last = head
  for (let i = head + 1; i < end; i++) {
    const l = lines[i]!
    if (!CONTENT(l)) continue
    const ind = indentOf(l)
    if (ind <= childIndent) break
    last = i
    const t = l.trim()
    if (t.startsWith('-')) {
      const m = LIST_ENTRY.exec(t)
      const item = m ? (m[1] ?? m[2] ?? m[3] ?? '') : ''
      const eq = item.indexOf('=')
      if (!m || eq <= 0) {
        ok = false
        continue
      }
      entries.push({ idx: i, indent: ind, name: item.slice(0, eq), raw: item.slice(eq + 1), list: true })
    } else {
      const m = MAP_ENTRY.exec(t)
      const v = (m?.[2] ?? '').trim()
      if (!m || /^[|>&*!\[{]/.test(v) || v === '') {
        ok = false
        continue
      }
      entries.push({ idx: i, indent: ind, name: m[1]!, raw: v, list: false })
    }
  }
  const forms = new Set(entries.map((e) => e.list))
  const indents = new Set(entries.map((e) => e.indent))
  if (forms.size > 1 || indents.size > 1) ok = false
  return { entries, ok, last }
}

function locate(text: string, service: string): Located | { reason: string } {
  const { lines, eol } = split(text)
  const all = scan(lines)
  if (!all) return { reason: 'The text is written in a form that cannot be edited here.' }
  const s = all.find((x) => x.name === service)
  if (!s) return { reason: `The service ${service} is not found in the text.` }
  if (s.rest !== '') return { reason: `The service ${service} is written on one line.` }
  const body = lines.findIndex((l, i) => i > s.head && i < s.end && CONTENT(l))
  if (body < 0 || indentOf(lines[body]!) <= s.sIndent) return { reason: `The service ${service} has no settings.` }
  const childIndent = indentOf(lines[body]!)
  return { lines, eol, head: s.head, end: s.end, last: s.last, childIndent, unit: childIndent - s.sIndent }
}

/** Every service of the text with what this form needs to know about it. */
export function readServices(text: string): ServiceInfo[] {
  const { lines } = split(text)
  const all = scan(lines)
  if (!all) return []
  return all.map((s) => {
    const info: ServiceInfo = { name: s.name, image: '', environment: [], farmEnv: [], hasFarmEnv: false }
    const body = lines.findIndex((l, i) => i > s.head && i < s.end && CONTENT(l))
    if (body < 0) return info
    const ci = indentOf(lines[body]!)
    if (ci <= s.sIndent) return info
    for (let i = s.head + 1; i < s.end; i++) {
      const l = lines[i]!
      if (!CONTENT(l) || indentOf(l) !== ci) continue
      const m = KEY.exec(l.trim())
      if (!m) continue
      const key = m[1] ?? m[2] ?? m[3]!
      const rest = (m[4] ?? '').replace(/\s+#.*$/, '').trim()
      if (key === 'image') info.image = unwrap(rest)
      if (key === 'environment' || key === 'x-farm-env') {
        const target = key === 'environment' ? info.environment : info.farmEnv
        if (rest === '') {
          for (const e of block(lines, i, s.end, ci).entries) target.push({ name: e.name, value: unwrap(e.raw) })
        }
        if (key === 'x-farm-env' && rest !== '' && rest !== '{}' && rest !== '[]') info.hasFarmEnv = true
      }
    }
    if (info.farmEnv.length > 0) info.hasFarmEnv = true
    return info
  })
}

/** The lines to paste under a service when the text cannot be edited here. */
export function farmEnvSnippet(vars: FarmVar[]): string {
  return ['x-farm-env:', ...vars.map((v) => `  ${v.name}: ${yamlValue(v.value)}`)].join('\n')
}

/**
 * Sets variables in the x-farm-env of one service. A variable that is already there gets the new value in place,
 * new ones go to the end of the block; the other variables, comments and every other line stay.
 */
export function setFarmEnv(text: string, service: string, vars: FarmVar[]): EditResult {
  return edit(text, service, vars, false)
}

/**
 * Makes the x-farm-env of one service say exactly `vars`: a variable that is not among them is taken out, and one with
 * `was` is renamed in its place. A line that does not change stays as it was written.
 */
export function writeFarmEnv(text: string, service: string, vars: (FarmVar & { was?: string })[]): EditResult {
  return edit(text, service, vars, true)
}

function edit(text: string, service: string, vars: (FarmVar & { was?: string })[], exact: boolean): EditResult {
  const at = locate(text, service)
  if ('reason' in at) return { ok: false, reason: at.reason }
  const { lines, eol, head, end, childIndent, unit } = at
  let xline = -1
  for (let i = head + 1; i < end; i++) {
    if (CONTENT(lines[i]!) && indentOf(lines[i]!) === childIndent && /^x-farm-env\s*:/.test(lines[i]!.trim())) {
      if (xline >= 0) return { ok: false, reason: 'x-farm-env is written twice.' }
      xline = i
    }
  }
  const out = lines.slice()
  if (xline < 0) {
    if (vars.length === 0) return { ok: true, text }
    const pad = ' '.repeat(childIndent)
    const add = [`${pad}x-farm-env:`, ...vars.map((v) => `${pad}${' '.repeat(unit)}${v.name}: ${yamlValue(v.value)}`)]
    out.splice(at.last + 1, 0, ...add)
    return { ok: true, text: out.join(eol) }
  }
  const rest = /^x-farm-env\s*:(.*)$/.exec(lines[xline]!.trim())![1]!.replace(/\s+#.*$/, '').trim()
  if (rest !== '' && rest !== '{}') return { ok: false, reason: 'x-farm-env is written on one line.' }
  const b = block(lines, xline, end, childIndent)
  if (!b.ok) return { ok: false, reason: 'x-farm-env has a line that cannot be edited here.' }
  const pad = ' '.repeat(childIndent)
  if (rest === '{}') out[xline] = `${pad}x-farm-env:`
  const indent = b.entries.length > 0 ? b.entries[0]!.indent : childIndent + unit
  const list = b.entries[0]?.list ?? false
  const fresh: string[] = []
  for (const v of vars) {
    const e = b.entries.find((x) => x.name === (v.was ?? v.name))
    const item = list ? `${' '.repeat(indent)}- ${yamlValue(v.name + '=' + v.value)}` : `${' '.repeat(indent)}${v.name}: ${yamlValue(v.value)}`
    if (!e) {
      fresh.push(item)
      continue
    }
    if (exact && e.name === v.name && unwrap(e.raw) === v.value) continue
    const comment = /^["']/.test(e.raw) ? '' : (/\s+#.*$/.exec(e.raw)?.[0] ?? '')
    out[e.idx] = item + comment
  }
  out.splice(b.last + 1, 0, ...fresh)
  if (exact) {
    const keep = new Set(vars.map((v) => v.was ?? v.name))
    const gone = b.entries.filter((e) => !keep.has(e.name)).map((e) => e.idx)
    // no variable is left: the key goes too, an empty one says nothing
    if (vars.length === 0) gone.push(xline)
    for (const i of gone.sort((x, y) => y - x)) out.splice(i, 1)
  }
  return { ok: true, text: out.join(eol) }
}
