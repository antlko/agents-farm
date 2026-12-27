// The help registry: every text behind a "?" button, by id. Each part belongs to the pages it explains.
import { agentsHelp } from './agents'
import { otherHelp } from './other'
import { pipelinesHelp } from './pipelines'

export interface HelpEntry {
  /** the name of what is explained; the button is called "Help: <label>" */
  label: string
  /** at most 3 sentences */
  text: string
  /** the anchor of the FAQ section behind "Read more" */
  faq: string
}

export const help = { ...pipelinesHelp, ...agentsHelp, ...otherHelp }
export type HelpId = keyof typeof help
