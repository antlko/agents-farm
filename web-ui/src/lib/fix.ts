/** A fix is shown as a copyable command only when it really is one; prose wraps as normal text. */
export function isCommand(fix: string): boolean {
  return /^(farm-node|docker|curl)(\s|$)/.test(fix.trim())
}
