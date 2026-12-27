import { describe, expect, it } from 'vitest'
import type { ProfileLimits } from '../api/types'
import { barTone, cellBars, cellLabel, creditsText, creditsUsed, hasReset, noLimitsText, percentText, resetText, windowName } from './limits'

const now = new Date('2027-01-15T08:00:00Z')
const lim = (over: Partial<ProfileLimits> = {}): ProfileLimits => ({ observed_at: now.toISOString(), windows: [], extra: null, ...over })

describe('limits', () => {
  it('bar colours: grey below 60, amber below 80, red from 80', () => {
    expect([0, 59.9, 60, 79.9, 80, 100].map(barTone)).toEqual(['ok', 'ok', 'warn', 'warn', 'high', 'high'])
  })
  it('percent text', () => {
    expect([42, 42.4, 5.5, 0, 100].map(percentText)).toEqual(['42%', '42%', '5.5%', '0%', '100%'])
  })
  it('the cell shows the session and the week, only with a percent', () => {
    const l = lim({
      windows: [
        { kind: 'weekly_model', label: 'Opus', percent: 9, status: 'ok', resets_at: null },
        { kind: 'weekly', label: '', percent: 81, status: 'warning', resets_at: null },
        { kind: 'session', label: '', percent: null, status: 'ok', resets_at: null },
      ],
    })
    expect(cellBars(l, now)).toEqual([{ name: 'Week', percent: 81 }])
    expect(cellLabel(cellBars(l, now))).toBe('Week 81%')
    expect(cellBars(null, now)).toEqual([])
  })
  it('a percent is not shown after its window has reset', () => {
    const l = lim({ windows: [{ kind: 'weekly', label: '', percent: 92, status: 'warning', resets_at: '2027-01-15T07:59:00Z' }] })
    expect(cellBars(l, now)).toEqual([])
    expect(hasReset(l.windows[0]!, now)).toBe(true)
    expect(hasReset({ resets_at: '2027-01-15T09:00:00Z' }, now)).toBe(false)
    expect(hasReset({ resets_at: null }, now)).toBe(false)
  })
  it('credits are worth a line when they pay now or something was spent', () => {
    const e = { in_use: false, used_cents: null, limit_cents: 5000, currency: 'USD' }
    expect(creditsUsed(null)).toBe(false)
    expect(creditsUsed(e)).toBe(false)
    expect(creditsUsed({ ...e, used_cents: 0 })).toBe(false)
    expect(creditsUsed({ ...e, used_cents: 1 })).toBe(true)
    expect(creditsUsed({ ...e, in_use: true })).toBe(true)
  })
  it('window names', () => {
    expect(windowName({ kind: 'weekly_model', label: 'Opus' })).toBe('Week, Opus')
    expect(windowName({ kind: 'session', label: '' })).toBe('Session')
    expect(windowName({ kind: 'other', label: '' })).toBe('Other')
  })
  it('reset text: relative first, and says when it is not reported', () => {
    expect(resetText(null, now)).toBe('Reset time not reported')
    expect(resetText('2027-01-15T10:00:00Z', now)).toMatch(/^Resets in 2 h, /)
    expect(resetText('2027-01-15T07:00:00Z', now)).toMatch(/^Resets now/)
  })
  it('credits: spent of the monthly cap, never a made-up number', () => {
    expect(creditsText({ in_use: true, used_cents: 1250, limit_cents: 5000, currency: 'USD' })).toMatch(/12\.50.* spent of .*50\.00.* a month/)
    expect(creditsText({ in_use: true, used_cents: 1250, limit_cents: null, currency: 'USD' })).toMatch(/spent, no cap reported$/)
    expect(creditsText({ in_use: true, used_cents: null, limit_cents: null, currency: '' })).toBe('On, amounts not reported')
    expect(creditsText({ in_use: true, used_cents: 5, limit_cents: null, currency: 'ZZZZ' })).toContain('5')
  })
  it('one sentence why nothing is shown', () => {
    expect(noLimitsText({ harness: 'claude', auth: 'api_key' })).toMatch(/API key/)
    expect(noLimitsText({ harness: 'codex', auth: 'subscription' })).toMatch(/Codex does not tell/)
    expect(noLimitsText({ harness: 'claude', auth: 'subscription' })).toMatch(/Nothing was reported yet/)
  })
})
