/** The anchor of an address, without "#". A damaged one ("#100%") is given as it is: the pages say that they do not know it. */
export function anchorOf(hash: string): string {
  const raw = hash.replace(/^#/, '')
  try {
    return decodeURIComponent(raw)
  } catch {
    return raw
  }
}
