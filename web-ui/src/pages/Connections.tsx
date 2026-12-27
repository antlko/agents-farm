import { PageTitle } from '../ui'
import { GitAccountsSection } from './GitAccounts'

/**
 * The Connections page (spec 8.1): the services the farm is connected to. "Git accounts" is the first section;
 * other services can join later as sections of their own.
 */
export function ConnectionsPage() {
  return (
    <>
      <PageTitle title="Connections" help="connections.page" />
      <GitAccountsSection />
    </>
  )
}
