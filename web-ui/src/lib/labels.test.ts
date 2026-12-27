import { agentMark, PROPOSAL_KIND_LABEL, stepStatusLabel } from './labels'

describe('labels', () => {
  it('names every kind of suggestion', () => {
    expect(Object.values(PROPOSAL_KIND_LABEL)).toEqual(['Fact', 'Rules', 'Repository rules', 'Skill', 'Agent', 'Setup script'])
  })
  it('marks agents', () => {
    expect(agentMark({ source: 'builtin', replaces: '' })).toBe('Built in')
    expect(agentMark({ source: 'farm', replaces: 'builtin' })).toBe('Changed')
    expect(agentMark({ source: 'farm', replaces: '' })).toBe('Added by you')
    expect(agentMark({ source: 'project', replaces: 'farm' })).toBe('Changed for this project')
    expect(agentMark({ source: 'project', replaces: '' })).toBe('Added for this project')
  })
  it('keeps the step labels', () => {
    expect(stepStatusLabel('rejected')).toBe('Sent back')
  })
})
