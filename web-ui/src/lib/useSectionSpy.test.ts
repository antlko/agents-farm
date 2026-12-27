import { describe, expect, it } from 'vitest'
import { lineShift, sectionAt } from './useSectionSpy'

const tops = (...t: number[]) => t.map((top, i) => ({ id: `s${i}`, top }))

describe('sectionAt', () => {
  it('marks the first section before any heading has passed the reading line', () => {
    expect(sectionAt(tops(300, 700), '', 800, false)).toBe('s0')
  })
  it('marks the last heading that has passed the reading line', () => {
    expect(sectionAt(tops(-900, -200, 60, 500), '', 800, false)).toBe('s2')
  })
  it('keeps the linked section when the next short one is above the line too', () => {
    expect(sectionAt(tops(-300, 16, 100), 's1', 800, false)).toBe('s1')
  })
  it('lets go of the linked section once it has scrolled away', () => {
    expect(sectionAt(tops(-300, -40, 20), 's1', 800, false)).toBe('s2')
  })
  it('marks the last section at the end of the page, or the linked one if it is in view', () => {
    expect(sectionAt(tops(-900, 400, 600), '', 800, true)).toBe('s2')
    expect(sectionAt(tops(-900, 400, 600), 's1', 800, true)).toBe('s1')
  })
})

describe('lineShift', () => {
  it('leaves the reading line alone at the top of a page and far from its end', () => {
    expect(lineShift(800, 0, 100)).toBe(0)
    expect(lineShift(800, 300, 5000)).toBe(0)
  })
  it('moves the line down near the end, so a short section before the last one is marked too', () => {
    const shift = lineShift(800, 2000, 300)
    expect(shift).toBe(380)
    expect(sectionAt(tops(-900, 450, 700), '', 800, false)).toBe('s0')
    expect(sectionAt(tops(-900, 450, 700), '', 800, false, shift)).toBe('s1')
  })
})
