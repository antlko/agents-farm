# Round 1 UI design (C1-C5, B1-B2, G1)


Scope: design only. No repository file was changed. Paths are relative to the repository root.

## 0. Findings in the current code (root causes)

| Item | Cause | Where |
|---|---|---|
| C1 raw JSON in log | `Render` returns the raw line for every event type it does not list (`return string(line)`), for Claude and Codex | `backend/internal/node/harness/claude.go`, `codex.go` |
| C1 hard to read | The log is one `<pre>`; a tool result is cut to its first line (160 chars); no structure in the bytes | `web-ui/src/components/LogView.tsx`, `claude.go` |
| C3 no gap | `.task-page > .tabs + * { margin-top: 0 }` removes it on purpose | `web-ui/src/styles/pages.css` |
| C4 select arrow | Native chevron, `padding: 7px 11px` on `select` | `web-ui/src/styles/base.css` |
| C2 log not reachable from a step | `LogView` keeps step and attempt in local state; `Task.tsx` never passes `initialStep` | `pages/Task.tsx`, `LogView.tsx` |
| B1/B2 | Question is printed with `prewrap`; list subtitle is `firstLine(question, 100)` | `pages/Task.tsx`, `backend/internal/api/tasks.go` |

## 1. Dependencies (versions from `npm view`, 2026-12-23)

| Package | Version | Licence | Why |
|---|---|---|---|
| `react-markdown` | 10.1.0 | MIT | Renders to React elements, no `dangerouslySetInnerHTML`; safe by default, raw HTML is not rendered |
| `remark-gfm` | 4.0.1 | MIT | Tables, task lists, autolinks |
| `@dnd-kit/core` | 6.3.1 | MIT | Pointer, touch and keyboard sensors, screen reader announcements |
| `@dnd-kit/sortable` | 10.0.0 | MIT | Sortable list preset |
| `@dnd-kit/utilities` | 3.2.2 | MIT | CSS transform helper |

Size, gzip, React external (deno.bundlejs.com): markdown pair **51.1 kB**; dnd-kit trio **17.4 kB**. Lazy-load the markdown renderer (`React.lazy`).

- Needs approval: `package.json` is frozen and `docs/ARCHITECTURE.md` section 2 forbids new dependencies without asking.
- `react-markdown` brings the unified/remark tree (many small transitive packages). `rehype-sanitize` is not needed while there are no rehype plugins. Never add `rehype-raw`.
- Rejected: `marked` 18.4.4 + `dompurify` 3.5.2 (HTML string injection); `@dnd-kit/react` 0.5.4 (pre-1.0); `@atlaskit/pragmatic-drag-and-drop` 4.0.2 (keyboard reordering is yours to build); `@hello-pangea/dnd` 18.0.1 (pulls redux); `sortablejs` 1.15.7 (no keyboard support).
- Risk: `@dnd-kit/core` was last modified 2024-12. Fallback with zero dependencies: ship only arrows plus a ~80-line Pointer Events drag. The arrows are required anyway.
- No dependency for: log virtualisation (CSS `content-visibility: auto`), ANSI (strip with a regex), syntax highlighting, lightbox (reuse `Dialog`).

Shared `<Markdown>` wrapper rules:
- Keep the default `urlTransform` (do not override). Links get `target="_blank" rel="noopener noreferrer"`.
- `img`: render only same-origin artifact paths; anything else becomes a text link. CSP already has `img-src 'self' data:` (`api/app.go`).
- Headings are shifted down (`#` -> `h3`) so agent text cannot break the page outline. Wide tables and code scroll inside their box.
- Agent text is untrusted: it is content, never UI. Buttons and actions never come from markdown.

## 2. (a) Pipeline progress tracker (C2)

Borrowed patterns: GitHub Actions auto-expands failed steps and keeps earlier attempts in a "Latest" dropdown; Buildkite separates "waiting for input" (pause icon) from waiting on dependencies (clock); GitLab orders failed and manual jobs first. Here: one linear pipeline, so a single line with nodes, no graph.

Desktop (>= 640px), replaces `.strip`:

```
   (v)==============(v)==============(||)- - - - - - (4)- - - - - - (5)
   Code             Tests            Review          Approve        Pull request
   Passed . 12 min  Passed . 2 min   Needs you       Not started    Not started
   2 attempts       Round 2 of 4                                                
                    ^^^^^ selected: underline + bold, the log below shows it
```

| State (`segments[i]`) | Circle (28px) | Glyph | Extra |
|---|---|---|---|
| passed | `--success` fill | check, white | line after it solid green |
| running | `--primary` fill | dot, white | pulsing ring; phase text ("Preparing", "Running") from `phase` |
| waiting (question, approval, worker lost) | `--warning` fill | `?` / eye / pause, **dark** `--text` | static; white on amber is about 2.9:1, below 3:1 |
| failed | `--error` fill | x, white | label `--text-red` |
| pending | white, 2px `--border-control` | step number | dashed line before it |
| canceled task | `--neutral` outline | minus | no pulse |

Retries: `loops_used` + `pipeline.steps[i].on_fail.max` give "Round N of M" (same wording as the server subtitle). `runs.length > 1` gives "N attempts". While a fix loop runs, draw a small return mark under the failing node: `<- back to Code`. All data is already in `TaskDetail`; no backend change.

Click behaviour:
- Node with runs: `setParams({tab:'log', step: key})`; optional `attempt`. `LogView` becomes controlled by the URL (deep link, back button works).
- Approve while waiting: opens Result and scrolls to the approve buttons.
- Pull request with `pr_url`: the node shows an external-link icon and opens the PR.
- Node without runs: plain text, not a button.

Mobile (< 640px): vertical stepper, same markup, CSS only. No horizontal scroll.

```
 (v)  Code            Passed . 12 min      >
  |
 (v)  Tests           Passed . Round 2/4   >
  |
 (||) Review          Needs you            >
  :
 (4)  Approve         Not started
```

Accessibility:
- `<ol aria-label="Pipeline progress">`; current node has `aria-current="step"`; each button has a full name: "Tests, failed, round 2 of 4. Show log".
- State = glyph + word + colour, never colour alone. Lines and icons are `aria-hidden`.
- Hit area at least 44px (label is part of the button). Focus uses `--focus-ring`.
- One `role="status"` line announces changes ("Review needs your answer"); nodes themselves are not live.

```css
.node-running::after { content:''; position:absolute; inset:-4px; border-radius:50%;
  border:2px solid var(--primary); animation:pulse 1.6s ease-out infinite; }
@keyframes pulse { from{transform:scale(.9);opacity:.9} to{transform:scale(1.35);opacity:0} }
@media (prefers-reduced-motion: reduce){ .node-running::after{animation:none;opacity:.45;transform:none} }
```

## 3. (b) Pipeline editor (G1)

Replaces `StepStrip`, "Move earlier/later" and "Insert after X:". Same component for New task (and later the Pipelines page).

```
 [:: Code      ] (+) [:: Tests     ] (+) [:: Review   *] (+) [ Approve  L] -> [ Pull request L]
 [   Claude    ]     [   make test ]     [   Codex     ]     [ You       ]    [ To base branch]
                        <- back to Code, up to 3 times       
                     selected card (*) toolbar:  [<] [>] [Remove]

 (+) opens a menu:  | Agent step     writes code          |
                    | Check step     runs a script        |
                    | Review step    reads the changes    |
```

Mobile: cards stack vertically, full width; arrows are up/down; `+` sits between cards; the settings panel opens inline under the selected card (not at the bottom of the page).

```
 [::] Code    Claude            [^][v][x]
      ( + )
 [::] Tests   make test         [^][v][x]
      ( + )
 [L]  Approve You
```

Interaction:
- Drag only by the `::` handle (`touch-action:none` on the handle, so the page still scrolls). Pointer activation distance 5px, touch delay 200ms. Click elsewhere on the card selects it.
- Arrows are the single-pointer alternative to dragging (WCAG 2.2, 2.5.7). Keyboard: focus handle, Space to lift, arrows, Space to drop, Esc to cancel. Also Alt+Arrow on a focused card.
- Unavailable arrow: `aria-disabled` with a tooltip and hidden text giving the reason ("A check needs a Code step before it"). Keep focus on the moved card after every move.
- Approve and Pull request: lock icon, no handle, no `+` after Approve.
- `+` is an icon button with `aria-label="Add step after Tests"`; menu uses `role="menu"`, arrows and Esc.
- Live region: "Review moved to position 2 of 5." / "Cannot move there: ...".
- Keep "Changed for this task only" + "Undo changes" under the list.

Logic (`lib/pipelineEdit.ts`, pure and unit-testable):
- Add `moveStepTo(spec, id, index): { spec } | { error }`; arrows and drag both call it. `moveStep` today only swaps neighbours.
- Proposed: when a check or review moves so that its `on_fail.goto` is no longer earlier, retarget to the nearest previous agent step and say so. Today such a move is silently refused.

Field notes for the other items: check step `Command` becomes a mono `textarea` labelled "Script" (G2); agent/review get a "Model" select (G3); slots default 1 (F2).

Optional, not recommended this round: the same read-only list could replace `PipelineDiagram` and `@xyflow/react`; the spec names React Flow, so that is the orchestrator's call.

## 4. (c) Question card (A2, B1, B2)

Replaces the warning `Notice` and the separate "Answer" toggle: the form is on the page, above the tracker.

```
+-| The agent has 3 questions ------------------------------ Code . asked 4 min ago -+
| 1  How long should we keep old copies?                                            |
|    > Details                                                  (closed by default) |
|    ( ) 7 days                                                                     |
|    (o) 30 days   (recommended)                                                    |
|    ( ) Other: [______________________________]                                    |
|-----------------------------------------------------------------------------------|
| 2  Which database holds the limits?                                               |
|    v Details                                                                      |
|      I checked `config.yaml` and the tests. Both `pg` and `sqlite` appear ...     |
|    [ your answer                                                                ] |
|-----------------------------------------------------------------------------------|
| 1 of 3 answered                               [Cancel task]   [ Send answers ]    |
+-----------------------------------------------------------------------------------+
```

Format without any protocol or DTO change: the agent still writes markdown to `/farm/out/question.md`; `question` stays one string and the answer stays one `text`. The prompt (`backend/internal/prompt`) requires:

```
## <short question, max 80 characters>
<what was checked, why it matters>
Options:
- 30 days (recommended)
- 7 days
```

- UI splits on `## ` headings outside code fences. Title = heading; details = body; `Options:` list = radios.
- Fallback (old tasks, agent ignored format): title = first line cut at 80 chars without markdown marks; details = whole text, open if it is short (< 300 chars). One textarea.
- Answer sent as `## <title>\n<answer>` per question. All questions required; "Decide yourself" is a valid option.
- Backend follow-up: subtitle must strip `## ` and say "3 questions: <first title>".
- A structured `question.json` would be stricter but changes the frozen protocol and DTOs; not needed now.

Accessibility: each question is a `fieldset` whose `legend` is the title; Details is native `<details>`; Cmd/Ctrl+Enter submits; keep drafts in `localStorage` keyed by task and attempt; do not steal focus on live refetch; on submit failure keep the text.

## 5. (d) "Result" tab (C5), replaces "Diff"

Tabs: `Result | Log | Details`. Keep `?tab=diff` as an alias of `result`.

```
 Result   Log   Details
                                                                 <- 16px gap
 +- What was done ------------------------------------------------------------+
 | Card limits now reset at midnight in the account's time zone.              |
 |                                                                            |
 | Decisions                                                                  |
 |  . Stored limits in cents, because ...                                     |
 |  . Did not migrate old rows: ...                                           |
 | Not done / risks                                                           |
 |  . No test for the daylight saving change                                  |
 | > Full report                                                    (closed)  |
 +----------------------------------------------------------------------------+
 +- Checks (from the farm, not written by the agent) -------------------------+
 |  (v) Tests   make test   exit 0   2 min   round 2                  [log]   |
 |  (v) Review  Codex: ok. "Looks good."                              [log]   |
 |  (!) Tests were changed: 2 files                                   [show]  |
 +----------------------------------------------------------------------------+
 +- Screenshots (3) ----------------------------------------------------------+
 |  [thumb]      [thumb]      [thumb]                                         |
 |  Settings     Empty state  Error                                           |
 +----------------------------------------------------------------------------+
 > Code changes   12 files  +214 -38                              (closed)
```

- "Checks" is built from `steps[].runs` (exit code, duration, review verdict). It costs no tokens and is the trustworthy part; the agent's text is labelled "Written by the agent".
- "Code changes" is the existing `DiffView` inside `<details>`, loaded on first open. The counts move from the tab label to this header. Tests changed: warning stays outside the disclosure and `[show]` opens the test files.
- Approve / Send back stay in the header; repeat them at the end of the report. Approval stays bound to `patch_sha256`.
- Screenshots: grid of buttons with real `alt` (caption or file name), opens in `Dialog` with previous/next.
- Empty states: running = "The report appears when the Code step finishes" + checks so far; no report file = show Checks, Code changes, and "The agent did not write a report".

Token budget: no extra agent run. The Code step prompt asks for `/farm/out/report.md` at the end: `## Summary` (max 80 words), `## Decisions`, `## Not done`, `## Details` (max ~500 words); cap the file at 32 KB.

Backend needed (frozen files, orchestrator): report text in the result upload; artifact upload and `GET /api/tasks/{id}/artifacts/{name}`; fields on `TaskDetail`. Screenshots: PNG/JPEG only (check magic bytes, no SVG), count and size caps, `nosniff`. Secret masking cannot redact pixels: say so in the prompt and in `docs/SECURITY.md`.

## 6. (e) Readable step log (C1)

```
 Tests . [Attempt 1 x] [Attempt 2 *]            on build-server . 3 min . * Live
 [All] [Messages] [Commands] [Errors 1]   [Search log____]   [Raw] [Copy]
 +----------------------------------------------------------------------------+
 | -- Prepared the workspace ------------------------------------- > 4 lines  |
 | I will look at how limits are reset.                                       |
 | > Explored: 7 files read, 3 searches                                       |
 | > $ npm test                                                      ok       |
 | v $ go test ./...                                              exit 1      |
 |     --- FAIL: TestReset (0.00s)                                            |
 |         limits_test.go:42: got 0, want 100                                 |
 |     ... 180 more lines  [Show all]                                         |
 | > Edit internal/limits/reset.go                                            |
 | -- Changes: +214 -38 ----------------------------------------------------- |
 +--------------------------------------------------------- [v Jump to latest] +
```

- Entry kinds: agent message (markdown, always open), tool call (one line, output collapsed), farm note (small divider), error (open by default), unknown/raw (collapsed "Other event"). Consecutive read/search calls merge into one group.
- Filter chips + text search (search opens matching groups). "Raw" shows today's plain `<pre>`. Check steps have no agent events: plain terminal view, ANSI stripped, last lines visible.
- Failed step: scroll to the first error. Live: follow the tail only if already at the bottom (current `stick` logic), otherwise show "Jump to latest".
- Native `<details>/<summary>`; container is not `aria-live`; chips are `aria-pressed` buttons.
- Performance: render the last 500 entries + "Show earlier"; `content-visibility:auto`; parse only new chunks.

Data, two phases:
1. **UI only** (helps tasks #1 and #2 now): parser for today's text. `[farm] ` -> note; `[claude]`/`[codex] ` -> status; `> Name arg` -> tool, following two-space lines -> its output; a line that parses as JSON with a `type` -> collapsed raw; everything else -> message/plain. Heuristic (agent markdown quotes also start with `> `), so match known tool names for Claude.
2. **Worker** (needs a node update): write an unambiguous marker, U+001E + kind, at the start of records; keep more tool output (e.g. 40 lines or 4 KB); drop or mark unlisted events instead of printing JSON. Strip U+001E from agent and check output so records cannot be forged. Stays plain bytes, so the secret masker and deterministic replay keep working (JSON lines would need masking before escaping). `farm-node logs` must translate the markers (`cli/termsafe.go` would only drop the control byte).

## 7. (f) Selects and spacing (C3, C4)

```css
/* C4: base.css, after the input/select/textarea rule */
select:not([multiple]):not([size]) {
  appearance: none;
  padding-right: 34px;
  background: var(--bg-card) no-repeat right 11px center / 14px
    url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='%235a6474' stroke-width='2' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='m6 9 6 6 6-6'/%3E%3C/svg%3E");
  text-overflow: ellipsis;
}
@media (forced-colors: active) { select:not([multiple]):not([size]) { appearance: auto; } }

/* C3: pages.css: remove `.task-page > .tabs + *` from the margin-top:0 selector, then */
.task-page > .tabs + * { margin-top: 16px; }
.log { gap: 12px; }
.log-toolbar { gap: 12px; }
```

`data:` images are allowed by the CSP. Check `ProjectSettings`, `Worker` and `Pipelines` tabs for the same gap. In the log toolbar, replace the Step select with the tracker (keep the select under 640px only if the tracker is off screen) and the Attempt select with segmented buttons showing each result.

## 8. Order and tests

1. C3, C4 (CSS only).
2. Tracker + URL-controlled log (no backend, no dependency).
3. Log parser phase 1; worker markers phase 2.
4. Markdown + question card (UI + prompt).
5. Editor (`moveStepTo` tests first; test arrows with Testing Library; verify drag and touch in a real browser, jsdom has no layout).
6. Result tab (needs backend contract first).

Not verified: nothing was built or run; the designs were not tried in a browser; no real task log was read; the sizes are from bundlejs, not from this Vite build.

Sources: docs.github.com/actions/managing-workflow-runs/using-workflow-run-logs ; buildkite.com/docs/pipelines/build-page ; docs.gitlab.com/ci/pipelines ; vercel.com/changelog/deployment-logs-filtering-now-available ; github.com/remarkjs/react-markdown ; deno.bundlejs.com
