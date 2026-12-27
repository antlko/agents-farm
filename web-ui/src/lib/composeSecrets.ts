// What the Compose text of a started service says about project secrets. The server
// (backend/internal/compose) is the judge; this is the same reading, for a warning that
// updates while the person types. "$$" is a dollar sign, "${FARM_PASSWORD}" is the
// password of the step, "${NAME}" is a project secret.

const SECRET_NAME = /^[A-Z][A-Z0-9_]{0,63}$/

const RESERVED_NAMES = new Set([
  'PATH', 'HOME', 'USER', 'LOGNAME', 'SHELL', 'HOSTNAME', 'TMPDIR', 'TERM', 'PWD', 'IFS', 'ENV', 'BASH_ENV',
  'KUBECONFIG', 'NO_PROXY', 'BUILDX_CONFIG', 'OTEL_EXPORTER_OTLP_ENDPOINT', 'SSH_AUTH_SOCK', 'SSH_ASKPASS', 'SSH_ASKPASS_REQUIRE',
])
const RESERVED_PREFIXES = ['DOCKER_', 'DYLD_', 'LD_', 'SSL_', 'GIT_', 'FARM_', 'CONTAINER_', 'XDG_', 'BUILDKIT_', 'BUILDX_', 'COMPOSE_', 'CONTAINERD_', 'NODE_EXTRA_CA']
const RESERVED_SUFFIXES = ['_PROXY', '_CA_BUNDLE', '_CERT_FILE', '_CERT_DIR']

/** A project secret may not have this name (the server refuses it). */
export function reservedSecretName(name: string): boolean {
  return RESERVED_NAMES.has(name) || RESERVED_PREFIXES.some((p) => name.startsWith(p)) || RESERVED_SUFFIXES.some((s) => name.endsWith(s))
}

/** A name a project secret can have. */
export function validSecretName(name: string): boolean {
  return SECRET_NAME.test(name) && !reservedSecretName(name)
}

/** The project secrets the text refers to as ${NAME}, once each, in the order they appear. */
export function secretRefs(text: string): string[] {
  const out: string[] = []
  for (let i = 0; i < text.length; i++) {
    if (text[i] !== '$') continue
    if (text[i + 1] === '$') {
      i++
      continue
    }
    if (text[i + 1] !== '{') continue
    const end = text.indexOf('}', i)
    if (end < 0) break
    const name = text.slice(i + 2, end)
    if (validSecretName(name) && !out.includes(name)) out.push(name)
    i = end
  }
  return out
}

const SENSITIVE = /(PASSWORD|SECRET|TOKEN|KEY)/
const ENV_LINE = /^(\s*)(?:-\s*)?([A-Za-z_][A-Za-z0-9_.]*)\s*[:=]\s*(.*?)\s*$/

/** What a secret would be called for a variable written in plain text: its own name when it can be one. */
export function secretNameFor(variable: string): string {
  const up = variable.toUpperCase().replace(/[^A-Z0-9]+/g, '_').replace(/^_+|_+$/g, '')
  const name = /^[A-Z]/.test(up) ? up : `APP_${up}`
  return validSecretName(name) ? name : `MY_${name}`
}

/**
 * The variables of environment and x-farm-env whose name says secret (PASSWORD, SECRET, TOKEN, KEY)
 * and whose value is written in the text. A value made only of ${NAME} or ${FARM_PASSWORD} is fine.
 */
export function plainSecretVariables(text: string): string[] {
  const out: string[] = []
  let blockIndent = -1
  for (const line of text.split('\n')) {
    if (line.trim() === '' || line.trim().startsWith('#')) continue
    const indent = line.length - line.trimStart().length
    if (blockIndent >= 0 && indent <= blockIndent) blockIndent = -1
    const head = /^(\s*)(environment|x-farm-env)\s*:\s*(.*)$/.exec(line)
    if (head) {
      blockIndent = head[1]!.length
      continue
    }
    if (blockIndent < 0) continue
    const m = ENV_LINE.exec(line)
    if (!m) continue
    const name = m[2]!
    let value = m[3]!.replace(/\s+#.*$/, '')
    if (/^(['"]).*\1$/.test(value)) value = value.slice(1, -1)
    if (!SENSITIVE.test(name.toUpperCase()) || value === '') continue
    if (value.replace(/\$\{[A-Za-z0-9_]+\}/g, '') === '' ) continue // only references
    if (!out.includes(name)) out.push(name)
  }
  return out
}
