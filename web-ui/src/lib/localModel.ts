/** What a worker needs for a local model (any server that speaks the OpenAI or Anthropic API), and the commands to set it up. Text only: no state, easy to test. */

export type LocalHarness = 'opencode' | 'claude' | 'codex'
export type LocalWhere = 'here' | 'other'
export type LocalServer = 'ollama' | 'lmstudio' | 'llamacpp' | 'vllm' | 'strata' | 'other'

export const LOCAL_HARNESSES: { key: LocalHarness; label: string }[] = [
  { key: 'opencode', label: 'OpenCode' },
  { key: 'claude', label: 'Claude Code' },
  { key: 'codex', label: 'Codex' },
]

/**
 * The servers a local model can run in. port is the usual one on the machine itself ('' = none: type the address);
 * sharedPort is the one when it is shared to other machines, if that differs. codex: has /v1/responses (docs, untested);
 * null = not known, the doctor checks.
 */
export const LOCAL_SERVERS: { key: LocalServer; label: string; port: string; sharedPort?: string; codex: boolean | null; share: string }[] = [
  { key: 'ollama', label: 'Ollama', port: '11434', codex: true, share: 'On the machine with Ollama, start it with OLLAMA_HOST=0.0.0.0.' },
  { key: 'lmstudio', label: 'LM Studio', port: '1234', codex: true, share: 'On the machine with LM Studio, turn on "Serve on Local Network" in the server settings.' },
  { key: 'llamacpp', label: 'llama.cpp', port: '8080', codex: true, share: 'On the machine with llama.cpp, start llama-server with --host 0.0.0.0.' },
  { key: 'vllm', label: 'vLLM', port: '8000', codex: true, share: 'On the machine with vLLM, start it with --host 0.0.0.0.' },
  { key: 'strata', label: 'Strata', port: '47831', sharedPort: '47832', codex: true, share: 'On the machine with Strata, turn on sharing on its Serving page and set an API key there. Other machines use the address shown under "Address for other devices".' },
  { key: 'other', label: 'Another server (Basalt and others)', port: '', codex: null, share: 'On the machine with the server, make it listen on the network, not only on 127.0.0.1.' },
]

export const serverOf = (k: LocalServer) => LOCAL_SERVERS.find((s) => s.key === k)!

/** The address a container uses, as an example. Ports are the usual ones of the server; the doctor is the proof. '' for another server: no example. */
export function exampleUrl(where: LocalWhere, server: LocalServer = 'strata'): string {
  const s = serverOf(server)
  if (!s.port) return where === 'here' ? 'http://host.docker.internal:PORT' : 'http://<address of that machine>:PORT'
  return where === 'here' ? `http://host.docker.internal:${s.port}` : `http://<address of that machine>:${s.sharedPort ?? s.port}`
}

/** The address in the command: what was typed if it is a plain http(s) address; for a known server on this machine the example; else '' (no command, so nothing with a placeholder in it is ever offered: a shell reads < as a redirect). */
export function localUrl(typed: string, where: LocalWhere, server: LocalServer = 'strata'): string {
  const t = typed.trim()
  if (/^https?:\/\/[^\s'"`$\\<>]+$/.test(t)) return t
  return where === 'here' && serverOf(server).port ? exampleUrl('here', server) : ''
}

export function setupCommand(url: string, harness: LocalHarness): string {
  return `farm-node setup --local-url ${url} --local-harness ${harness}`
}

export const LOGIN_COMMAND = 'farm-node login local'

/** The short checklist for a choice, as plain sentences. */
export function checklist(where: LocalWhere, harness: LocalHarness, server: LocalServer = 'strata'): string[] {
  const s = serverOf(server)
  const out = [`${s.key === 'other' ? 'The server' : s.label} is running with a model loaded. Take its address and key from it.`]
  if (where === 'here') {
    out.push('Docker Desktop on Windows or macOS, or Docker Engine on Linux. On Linux Engine a server that listens on 127.0.0.1 only is not reachable from a container: it must listen on the network.')
    out.push('Windows without Docker Desktop yet: install the worker with the PowerShell command of Connect worker plus -DockerDesktop. It installs Docker Desktop when it is missing. The commands below are typed in the Ubuntu window.')
    out.push('A worker that is already connected and has its own Docker in Ubuntu: remove it there (sudo apt-get remove -y docker.io), then run that PowerShell command again with -DockerDesktop and without a token. Untested.')
  } else {
    out.push(s.share)
    out.push("Use that machine's IP address or Tailscale name, and allow the port in its firewall (Windows Firewall).")
    out.push('This worker needs only Docker. Plain http is fine over Tailscale; on a network you do not trust the key and the code travel unencrypted.')
  }
  out.push(harness === 'opencode' ? 'Nothing to install for OpenCode: the worker builds it into one extra image the first time.' : `Nothing to install for ${harness === 'claude' ? 'Claude Code' : 'Codex'}: the worker has it in its image.`)
  if (harness === 'claude') out.push('Claude Code sends a large system prompt: give the model a context of 64K or more.')
  if (harness === 'codex') {
    if (server === 'ollama') out.push('Codex needs /v1/responses: Ollama has it from version 0.13.3.')
    else if (server === 'other') out.push('Codex needs /v1/responses. Not known for this server: farm-node doctor checks.')
  }
  return out
}
