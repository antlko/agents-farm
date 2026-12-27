import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { answerOf, DECIDE_YOURSELF, fallbackQuestions } from '../components/QuestionCard'
import { renderApp } from '../test-utils'

describe('question card helpers', () => {
  it('turns raw text into one question with a short title', () => {
    expect(fallbackQuestions('## How long?\nWe keep them 7 days now.')).toEqual([{ title: 'How long?', details: '## How long?\nWe keep them 7 days now.', options: [], recommended: null }])
    expect(fallbackQuestions('Just one line')[0]).toMatchObject({ title: 'Just one line', details: '' })
    expect(fallbackQuestions('x'.repeat(200))[0]!.title).toHaveLength(80)
    expect(fallbackQuestions(null)[0]!.title).toBe('The agent has a question')
  })
  it('builds the answer text from the choice', () => {
    const q = { title: 't', details: '', options: ['a', 'b'], recommended: 1 }
    expect(answerOf(q, { choice: null, other: '' })).toBe('')
    expect(answerOf(q, { choice: { kind: 'option', index: 1 }, other: '' })).toBe('b')
    expect(answerOf(q, { choice: { kind: 'other' }, other: '  x  ' })).toBe('x')
    expect(answerOf(q, { choice: { kind: 'other' }, other: '  ' })).toBe('')
    expect(answerOf(q, { choice: { kind: 'self' }, other: '' })).toBe(DECIDE_YOURSELF)
  })
})

describe('question card, task without parsed questions', () => {
  it('sends one free text answer', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/tasks/129')
    await screen.findByRole('heading', { name: 'The agent has 2 questions' })
    server.task(129)!.questions = []
    server.emit('task', { id: 129 })
    expect(await screen.findByRole('heading', { name: 'The agent has a question' })).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Other' }))
    await user.type(screen.getByRole('textbox'), '24 hours')
    await user.click(screen.getByRole('button', { name: 'Send answer' }))
    expect(await screen.findByText('Running')).toBeInTheDocument()
  })
})
