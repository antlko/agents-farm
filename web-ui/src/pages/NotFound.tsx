import { LinkButton, Empty } from '../ui'

export function NotFound() {
  return (
    <Empty title="This page does not exist" action={<LinkButton to="/" variant="primary">Back to the Control room</LinkButton>}>
      Check the address, or use the menu at the top.
    </Empty>
  )
}
