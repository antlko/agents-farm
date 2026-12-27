// One owner for document.title: "(2) #12 Fix login - Farm". The page sets its name, the shell sets the count.
let base = 'Farm'
let needs = 0

function apply(): void {
  document.title = `${needs > 0 ? `(${needs}) ` : ''}${base}`
}

export function setPageTitle(name: string | null): void {
  base = name ? `${name} - Farm` : 'Farm'
  apply()
}

export function setNeedsCount(n: number): void {
  needs = n
  apply()
}
