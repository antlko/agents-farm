// The diagrams of the FAQ. A FAQ text embeds one with a fenced block: ```diagram, then the name (see DIAGRAMS).
// Every box, label and number here must be true for the built farm: check it against src/faq when you change one.
import { Arrow, Box, Diagram, Frame, Lifeline, Note, Num } from './DiagramKit'

export function PartsDiagram() {
  return (
    <Diagram
      headline="The server decides, the worker does the work"
      title="The parts of the farm"
      desc="You use the dashboard of the server. The server keeps the data and decides what runs next. A worker asks the server for work every 3 seconds, starts a container, and the agent in it calls its model. If the step needs a database, the worker starts it next to the container and removes it after the step."
      width={780}
      height={300}
      caption="Workers always ask the server. Nothing connects to a worker, so a laptop behind a router works too."
    >
      <Box x={0} y={50} w={110} h={56} title="You" sub="in a browser" />
      <Frame x={150} y={20} w={210} h={270} label="SERVER" />
      <Box x={170} y={50} w={170} h={56} title="Dashboard" sub="the pages you see" />
      <Box x={170} y={130} w={170} h={56} title="API and dispatcher" sub="decides, writes prompts" hl />
      <Box x={170} y={210} w={170} h={56} title="Postgres and files" sub="tasks, memory, logs" />
      <Frame x={460} y={20} w={160} h={270} label="YOUR WORKER" />
      <Box x={475} y={50} w={130} h={56} title="farm-node" sub="asks for work" />
      <Box x={475} y={140} w={130} h={56} title="Container" sub="the agent works here" />
      <Box x={475} y={226} w={130} h={56} title="Services" sub="Postgres, Redis..." />
      <Box x={680} y={140} w={100} h={56} title="Models" sub="cloud or local" />
      <Arrow pts={[[110, 78], [170, 78]]} />
      <Arrow pts={[[255, 106], [255, 130]]} />
      <Arrow pts={[[255, 186], [255, 210]]} />
      <Arrow pts={[[475, 78], [410, 78], [410, 158], [340, 158]]} label="asks every 3 s" at={[410, 66]} />
      <Arrow pts={[[540, 106], [540, 140]]} label="starts" at={[552, 127]} anchor="start" />
      <Arrow pts={[[540, 196], [540, 226]]} label="uses" at={[552, 215]} anchor="start" />
      <Arrow pts={[[605, 168], [680, 168]]} label="calls" at={[642, 160]} />
    </Diagram>
  )
}

export function TaskFlowDiagram() {
  return (
    <Diagram
      headline="Every step goes through the queue and back to the server"
      title="How a task flows"
      desc="A step waits in the queue. A worker takes it and runs it. The server looks at the result and decides: the next step or an earlier one, a question for you, the end, or a failure."
      width={780}
      height={280}
      caption="The server writes the prompt when a worker takes the step. Each step is a new session of the agent. Your approval or answer sends a waiting task on."
    >
      <Box x={0} y={100} w={140} h={56} title="Queue" sub="waits for a worker" />
      <Box x={200} y={100} w={150} h={56} title="Worker runs it" sub="agent or script" />
      <Box x={420} y={100} w={150} h={56} title="Server decides" sub="reads the result" hl />
      <Box x={640} y={40} w={140} h={56} title="Done" sub="all steps passed" />
      <Box x={640} y={100} w={140} h={56} title="Needs you" sub="approval or answer" amber />
      <Box x={640} y={160} w={140} h={56} title="Failed" sub="step or limit failed" />
      <Arrow pts={[[140, 128], [200, 128]]} label="taken" at={[170, 118]} />
      <Arrow pts={[[350, 128], [420, 128]]} label="result" at={[385, 118]} />
      <Arrow pts={[[570, 128], [605, 128], [605, 68], [640, 68]]} />
      <Arrow pts={[[570, 128], [640, 128]]} amber />
      <Arrow pts={[[605, 128], [605, 188], [640, 188]]} />
      <Arrow pts={[[495, 156], [495, 240], [70, 240], [70, 156]]} label="next step, or back to an earlier one" at={[282, 230]} />
    </Diagram>
  )
}

export function LoopsDiagram() {
  return (
    <Diagram
      headline="A failed check or a rejected review sends the task back"
      title="Going back"
      desc="The steps Code, Check, Review, Approval and Pull request run in a row. A check that fails goes back to the agent step, at most as often as its max says. A review that rejects goes back too."
      width={760}
      height={250}
      caption="max is 1 to 10 and counts the returns. When it is used up, the task fails."
    >
      <Box x={0} y={50} w={120} h={56} title="Code" sub="agent" />
      <Box x={160} y={50} w={120} h={56} title="Check" sub="script or prompt" hl />
      <Box x={320} y={50} w={120} h={56} title="Review" sub="agent" />
      <Box x={480} y={50} w={120} h={56} title="Approval" sub="you" amber />
      <Box x={640} y={50} w={120} h={56} title="Pull request" sub="branch and PR" />
      <Arrow pts={[[120, 78], [160, 78]]} />
      <Arrow pts={[[280, 78], [320, 78]]} />
      <Arrow pts={[[440, 78], [480, 78]]} />
      <Arrow pts={[[600, 78], [640, 78]]} />
      <Arrow pts={[[200, 106], [200, 150], [80, 150], [80, 106]]} label="on_fail, max 3" at={[210, 168]} anchor="start" />
      <Arrow pts={[[380, 106], [380, 200], [40, 200], [40, 106]]} label="on_reject, with the remarks" at={[390, 218]} anchor="start" />
    </Diagram>
  )
}

export function SlotsDiagram() {
  return (
    <Diagram
      headline="A worker runs several steps at once, as many as it has slots"
      title="Slots on a worker"
      desc="One worker has four slots. A step with two slots and a step with one slot run at the same time, one slot is free. Another step needs two slots and waits until two are free."
      width={760}
      height={190}
      caption="A slot is 2 processors and 4 GB of memory unless the server is set up differently. A step takes 1 slot unless the pipeline says more."
    >
      <Frame x={0} y={0} w={540} h={130} label="ONE WORKER, 4 SLOTS" />
      <Box x={20} y={44} w={240} h={64} title="Step A" sub="2 slots" hl />
      <Box x={280} y={44} w={110} h={64} title="Step B" sub="1 slot" />
      <Box x={410} y={44} w={110} h={64} title="free" sub="1 slot" dashed />
      <Box x={590} y={44} w={150} h={64} title="Step C" sub="needs 2, waits" dashed />
      <Note x={665} y={134} text="until 2 slots are free" anchor="middle" />
    </Diagram>
  )
}

export function WorkerLostDiagram() {
  return (
    <Diagram
      headline="After 60 seconds of silence (the default) the step counts as lost"
      title="If a worker disappears"
      desc="The worker reports to the server every 10 seconds. Then the machine goes to sleep. After 60 seconds without a report the server counts the step as lost. With the setting ask, the task waits for you, and you choose to wait or to start the step again on another worker."
      width={680}
      height={400}
      caption="The setting of the task counts first, then that of the pipeline, then that of the project."
    >
      <Box x={20} y={0} w={120} h={44} title="Worker" />
      <Box x={280} y={0} w={120} h={44} title="Server" hl />
      <Box x={540} y={0} w={120} h={44} title="You" />
      <Lifeline x={80} y1={44} y2={290} />
      <Lifeline x={340} y1={44} y2={290} />
      <Lifeline x={600} y1={44} y2={290} />
      <Arrow pts={[[80, 80], [340, 80]]} label="report, every 10 s" at={[210, 70]} />
      <Arrow pts={[[80, 120], [340, 120]]} label="report" at={[210, 110]} />
      <Note x={96} y={166} text="machine sleeps" />
      <Note x={356} y={206} text="60 s without a report:" strong />
      <Note x={356} y={224} text="the step is lost" strong />
      <Arrow pts={[[340, 260], [600, 260]]} label="ask: wait, or run on another worker" at={[470, 250]} amber />
      <Note x={20} y={330} text="With wait the step waits until this worker is back." />
      <Note x={20} y={352} text="With retry it starts again at once on any suitable worker." />
      <Note x={20} y={374} text="If the worker comes back while the step still waits, the work goes on." />
    </Diagram>
  )
}

export function SecretPathDiagram() {
  return (
    <Diagram
      headline="A secret reaches only the step that names it"
      title="The path of a secret"
      desc="You enter the value in the project settings. The server stores it encrypted and notes every hand-over in the access log. Only a step that names the secret gets it, as an environment variable in its container. In the log the value shows as three stars."
      width={800}
      height={270}
      caption="Hiding the value in the log only prevents accidents. It is not a barrier."
    >
      <Box x={0} y={50} w={130} h={56} title="Settings" sub="you type it once" />
      <Box x={220} y={50} w={130} h={56} title="Server" sub="stored encrypted" hl />
      <Frame x={435} y={20} w={160} h={116} label="WORKER" />
      <Box x={450} y={50} w={130} h={56} title="Container" sub="environment variable" />
      <Box x={670} y={50} w={130} h={56} title="Log" sub="shows ***" />
      <Box x={220} y={170} w={130} h={56} title="Access log" sub="when, which step" />
      <Arrow pts={[[130, 78], [220, 78]]} label="the value" at={[175, 68]} />
      <Arrow pts={[[350, 78], [450, 78]]} label="only if named" at={[400, 68]} />
      <Arrow pts={[[580, 78], [670, 78]]} label="output" at={[625, 68]} />
      <Arrow pts={[[285, 106], [285, 170]]} label="every hand-over" at={[297, 142]} anchor="start" />
    </Diagram>
  )
}

export function IsolationDiagram() {
  return (
    <Diagram
      headline="The agent sees its container, not your machine"
      title="What is isolated on a worker"
      desc="Inside the container the agent can read the copy of the repository, its prompt and skills, the secrets of its step and the key of its own agent program. Outside, out of reach, are your home folder and SSH keys, the Docker of the machine, the key of the worker and the access token of the repository."
      width={680}
      height={260}
      caption="The network is open: an agent can reach the internet and your local network. Use a key with a spending limit."
    >
      <Frame x={0} y={0} w={320} h={240} label="IN THE CONTAINER, NEW FOR EACH STEP" />
      <Box x={20} y={36} w={280} h={40} title="Copy of the repository" />
      <Box x={20} y={86} w={280} h={40} title="Prompt and skills" />
      <Box x={20} y={136} w={280} h={40} title="Secrets of its step" hl />
      <Box x={20} y={186} w={280} h={40} title="Key of its own agent program" />
      <Frame x={360} y={0} w={320} h={240} label="OUT OF REACH" dashed />
      <Box x={380} y={36} w={280} h={40} title="Home folder and SSH keys" dashed />
      <Box x={380} y={86} w={280} h={40} title="Docker of the machine" dashed />
      <Box x={380} y={136} w={280} h={40} title="Key of the worker" dashed />
      <Box x={380} y={186} w={280} h={40} title="Access token of the repository" dashed />
    </Diagram>
  )
}

export function ConnectWorkerDiagram() {
  const xs = [0, 200, 400, 600]
  const items: [string, string][] = [
    ['Connect worker', 'button on the Control room'],
    ['Run the command', 'on the machine'],
    ['It sets up', 'program, Docker, sign-in'],
    ['Worker is online', 'asks for work every 3 s'],
  ]
  return (
    <Diagram
      headline="Connecting a worker takes one command"
      title="Connecting a worker"
      desc="Four steps. Press Connect worker on the Control room. Run the command on the machine. It installs the program, checks Docker and signs in your agents. The worker then asks the server for work."
      width={770}
      height={130}
      caption="No port has to be open. Windows works through WSL2."
    >
      {items.map(([t, s], i) => (
        <g key={t}>
          <Box x={xs[i]!} y={30} w={170} h={64} title={t} sub={s} hl={i === 3} />
          <Num x={xs[i]! + 14} y={30} n={i + 1} />
          {i < 3 && <Arrow pts={[[xs[i]! + 170, 62], [xs[i + 1]!, 62]]} />}
        </g>
      ))}
    </Diagram>
  )
}

/** The names a FAQ text may use after ```diagram. */
// eslint-disable-next-line react-refresh/only-export-components
export const DIAGRAMS: Record<string, () => React.JSX.Element> = {
  parts: PartsDiagram,
  'task-flow': TaskFlowDiagram,
  loops: LoopsDiagram,
  slots: SlotsDiagram,
  'worker-lost': WorkerLostDiagram,
  'secret-path': SecretPathDiagram,
  isolation: IsolationDiagram,
  'connect-worker': ConnectWorkerDiagram,
}
