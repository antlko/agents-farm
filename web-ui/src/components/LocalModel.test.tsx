import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { LocalModelFold, LocalModelSteps } from './LocalModel'

describe('Local model hints', () => {
  it('shows the command and the Docker Desktop hint for a model on this machine', () => {
    render(<LocalModelSteps />)
    expect(screen.getByText('farm-node setup --local-url http://host.docker.internal:11434 --local-harness opencode')).toBeInTheDocument()
    expect(screen.getByText('farm-node login local')).toBeInTheDocument()
    expect(screen.getAllByText(/-DockerDesktop/).length).toBeGreaterThan(0)
  })

  it('follows the choices and gives a command once an address is typed', async () => {
    const user = userEvent.setup()
    render(<LocalModelSteps />)
    await user.selectOptions(screen.getByLabelText('Model server'), 'strata')
    await user.selectOptions(screen.getByLabelText('Where is the model'), 'other')
    await user.selectOptions(screen.getByLabelText('Agent program'), 'codex')
    expect(screen.queryByText(/farm-node setup --local-url/)).not.toBeInTheDocument() // nothing with <placeholder> to paste
    expect(screen.queryByText(/\/v1\/responses/)).not.toBeInTheDocument() // Strata has it
    expect(screen.getByText(/Address for other devices/)).toBeInTheDocument()
    await user.type(screen.getByLabelText(/Address of the model/), 'http://gpu.tail1.ts.net:47832')
    expect(screen.getByText('farm-node setup --local-url http://gpu.tail1.ts.net:47832 --local-harness codex')).toBeInTheDocument()
  })

  it('is folded away until it is opened', async () => {
    const user = userEvent.setup()
    render(<LocalModelFold />)
    expect(screen.queryByText('farm-node login local')).not.toBeInTheDocument()
    await user.click(screen.getByText('Local model'))
    expect(screen.getByText('farm-node login local')).toBeInTheDocument()
  })

  it('offers a command per server, none for another server until its address is typed', async () => {
    const user = userEvent.setup()
    render(<LocalModelSteps />)
    await user.selectOptions(screen.getByLabelText('Model server'), 'lmstudio')
    expect(screen.getByText('farm-node setup --local-url http://host.docker.internal:1234 --local-harness opencode')).toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Model server'), 'strata')
    expect(screen.getByText('farm-node setup --local-url http://host.docker.internal:47831 --local-harness opencode')).toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Model server'), 'other')
    expect(screen.queryByText(/farm-node setup --local-url/)).not.toBeInTheDocument()
    await user.type(screen.getByLabelText(/Address of the model/), 'http://gpu-box.local:9931')
    expect(screen.getByText('farm-node setup --local-url http://gpu-box.local:9931 --local-harness opencode')).toBeInTheDocument()
  })

  it('says Ollama has /v1/responses for Codex and does not blame Strata', async () => {
    const user = userEvent.setup()
    render(<LocalModelSteps />)
    await user.selectOptions(screen.getByLabelText('Agent program'), 'codex')
    expect(screen.getByText(/Ollama has it from version 0\.13\.3/)).toBeInTheDocument()
    expect(screen.queryByText(/Strata/, { selector: 'li' })).not.toBeInTheDocument()
  })
})
