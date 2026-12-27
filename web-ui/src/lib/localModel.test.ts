import { describe, expect, it } from 'vitest'
import { checklist, exampleUrl, localUrl, setupCommand } from './localModel'

describe('local model hints', () => {
  it('builds the setup command for the chosen program', () => {
    expect(setupCommand('http://host.docker.internal:8791', 'opencode')).toBe('farm-node setup --local-url http://host.docker.internal:8791 --local-harness opencode')
    expect(setupCommand(localUrl('', 'here'), 'claude')).toContain('--local-harness claude')
  })
  it('takes a typed address only when it is a plain http(s) address', () => {
    expect(localUrl(' http://gpu.tail1.ts.net:8792 ', 'other')).toBe('http://gpu.tail1.ts.net:8792')
    expect(localUrl('http://x; rm -rf /', 'here')).toBe(exampleUrl('here'))
    expect(localUrl('gpu:8792', 'other')).toBe('')
    expect(localUrl('', 'other')).toBe('') // no command with a placeholder in it
    expect(localUrl('http://<name>:8792', 'other')).toBe('')
    expect(localUrl('', 'here')).toBe(exampleUrl('here'))
  })
  it('says what each choice needs', () => {
    const here = checklist('here', 'opencode').join(' ')
    expect(here).toContain('Docker Desktop')
    expect(here).toContain('-DockerDesktop')
    expect(here).toContain('OpenCode')
    const other = checklist('other', 'claude').join(' ')
    expect(other).toContain('Address for other devices')
    expect(other).toContain('only Docker')
    expect(other).toContain('64K')
    // Strata, LM Studio, llama.cpp and vLLM answer /v1/responses: no warning for them
    expect(checklist('other', 'codex', 'strata').join(' ')).not.toContain('/v1/responses')
    expect(checklist('other', 'codex', 'ollama').join(' ')).toContain('0.13.3')
    expect(checklist('other', 'codex', 'other').join(' ')).toContain('/v1/responses')
    expect(other).toContain('Windows Firewall')
    expect(here).toContain('127.0.0.1')
    expect(here).toContain('without a token')
  })
})
