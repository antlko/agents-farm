# Dashboard mockup: build description

Source: a design mockup of three pages, `Dashboard.dc.html`, `NewTask.dc.html` and `NewProject.dc.html` (not in the repository), each a 1360px-wide fluid page. All data in it is invented. UI language is English. Brand text is **"Farm"**.

## 1. Screens and navigation
Only three screens exist: **Control room**, **New task**, **New project**. Header nav: `Control room`, `Projects` (opens New project), `Pipelines` (dead link back to Control room). Links: "New task" button -> New task; "New project" (in New task) -> New project; Cancel -> Control room. No mock for: login, Projects list, Pipelines, Task detail/diff, Worker detail, Memory, Access, "Connect worker" dialog.

## 2. Design tokens (exact; **light only, the CSS has no dark theme**)
| Role | Value |
|---|---|
| Page bg / card bg / table head bg | `#F4F6F9` / `#FFFFFF` / `#F8F9FB` |
| Text / secondary text / neutral icon | `#14181F` / `#5A6474` / `#3B4557` |
| Card border / inner divider / control border | `#DDE1E8` / `#E7EAEF` / `#CDD3DD` |
| Hover: secondary button / table row | `#F3F5F8` / `#FAFBFC` |
| Header bg / nav inactive / accent (logo, active underline) / avatar bg | `#101626` / `#B4BDCF` / `#8FA6FF` / `#36405A` |
| Primary and working / focus ring | `#2C48D4` / `2px solid #6E8BFF`, offset 2px |
| Waiting-warning / error / done-free / queued-offline (dots, bars, borders) | `#C98A0C` / `#CF3F2A` / `#1C8F61` / `#8791A1` |
| Text green / text red (diff counts, "Remove", "No worker") | `#14734B` / `#B3321F` |
| Empty slot pip and pipeline segment / limit track / limit fill <=60% | `#DCE1E8` / `#E3E7ED` / `#5F6B7E` (>60 `#C98A0C`, >80 `#CF3F2A`) |
| Disabled button bg+border / text | `#E3E7ED` / `#5A6474`, `cursor: not-allowed` |
| Selected filter chip bg / text / count | `#14181F` / `#FFFFFF` / `#C9D0DC` |
| Project colors (sample) | payments `#4C66F0`, game `#D0528F`, homelab `#1C8F61` |

- Font `Geist, system-ui, sans-serif`, weights 400/500/600, base 14px, line-height 1.43, `font-variant-numeric: tabular-nums`. Mono `'Geist Mono', ui-monospace, monospace` 13px (command field). The mockup loads only Geist from Google Fonts, not Geist Mono: bundle both.
- Sizes: 28px/1.15/600/-0.02em (counter number); 22px/1.3/600/-0.015em (h1); 15px/600 (brand, card h2, side-panel title); 14px body; 13px secondary, table head, chips, field labels (500).
- Radius: 10 cards; 8 buttons, inputs, tiles; 7 branch select; 2 project square and limit bar; 1 pips/segments; 50% status dots and avatar. No shadows; selection = colored border plus `inset 0 0 0 1px` same color.
- Spacing: 12px between cards; 18px below h1; page `max-width 1288px`, padding `24px 24px 32px`; form section padding `18px 20px`; form label column 150px.

## 3. Shared components
- **Header**: min-height 56px, inner max-width 1288px, padding 0 24px; 22px outline-cube logo + "Farm"; nav gap 24px; active item white 500 with `inset 0 -2px 0 #8FA6FF`; inactive hover white; right 36px round account button (user initials, `aria-label="Account"`, no menu drawn).
- **Buttons**: secondary = white, 1px `#CDD3DD`, min-height 36px, padding 0 14px, weight 500; primary = `#2C48D4` bg+border, white; dark (`#14181F`) only "Connect GitHub"; text button = transparent, blue, 500.
- **Inputs/selects**: min-height 36px, padding 7px 11px (filter bar: height 34px, 13px; branch select 30px). Checkbox/radio 16px, `accent-color #2C48D4`.
- **Status marker**: 8px round dot + word (never color alone). Project marker: 8px square (radius 2) + name.
- **Card**: white, 1px `#DDE1E8`, radius 10; header padding `13px 16px 12px`. Tables: head 13px/500 secondary on `#F8F9FB`, cell padding `7px 12px` head, `11px 12px` body (16px at outer edges), rows divided by `#E7EAEF`.

## 4. Control room
Order: title row (h1 "Control room"; right: `Connect worker` secondary, `New task` primary); 4 counter cards; Workers + Alerts side by side (wraps); Tasks card. Wide tables scroll inside their card (workers min-width 780px, tasks 1080px).

**Counter cards** (grid `auto-fit, minmax(220px,1fr)`, gap 12; each a toggle button, padding 14px 16px): icon + name, big number, sub-line, and a 92x34 sparkline "Last 12 hours" (12 bars, width 5, step 7.6, height `max(1.5, v/max*30)`, color = card hue, opacity .32 except the latest).
| Card | Hue | Icon | Sub-line (sample) |
|---|---|---|---|
| Needs you | amber | eye | "Oldest 2 d" |
| Failed | red | circle "!" | "Latest 40 min ago" |
| Running | blue | circle play | "Longest 18 min" |
| Queued | gray | clock | "Waiting for a worker" |

Click sets the task status filter (again = back to All); selected card gets hue border + ring. Card counts cover all projects and ignore the filters.

**Workers** (flex `999 1 680px`; header right note "Weekly limits, used"). Columns: `Worker | Status | Slots | Claude | Codex`.
- Worker: 34px server-icon tile (same for all), name, second line: current work ("Card spending limits, 1 more", "Pause menu") / "Ready for a task" / "Not taking tasks" / "Last seen 3 h ago".
- Status: `Working` (blue), `Idle` (green), `Needs attention` (red), `Offline` (gray).
- Slots: "3 of 4" + one 14x4 pip per slot (used blue, free `#DCE1E8`, gap 2).
- Claude/Codex: "33%" + 84x4 bar, below "Resets Dec 24, 03:00"; or note only: "Not used", "Sign-in required", "No data".
- Sample workers: build-server, windows, ubuntu-laptop, office-linux, laptop. No empty state is drawn for zero workers.

**Alerts** (flex `1 1 290px`): rows are full-width buttons (target not defined): 18px colored icon, title, detail, age at right. Samples: "Low disk space" / "office-linux, 6 GB left" / "3 h" (red, disk); "Codex sign-in expired" / "ubuntu-laptop" / "5 h" (amber, key); "Claude limit at 84%" / "office-linux" / "1 d" (amber, triangle). Empty: "Nothing needs attention."

**Tasks**
- Toolbar: search "Search tasks" (200px; matches name + subtitle), selects `All projects`, `All workers`, sort `Newest first` | `Oldest first`.
- Chips with counts: `All, Needs you, Failed, Running, Queued, Done` (counts follow the project filter only).
- Columns (px): `Task` (name 500 + 13px subtitle), `Project` (100), `Status` (110), `Pipeline` (180), `Changes` (100), `Worker` (120), `Updated` (70, "2 min"/"1 h"/"2 d"), unnamed action (112; secondary button min-width 92, 13px).
- Pipeline cell: stage label over 36x4 segments (gap 3): green passed, amber waits for you, red failed, blue running, `#DCE1E8` not started.
- Changes: "+214" green, "−38" red (U+2212); omitted when zero.
- 8 rows, then text button "Show N more" (now: pages of 10 with Previous and Next). Empty: "No tasks match these filters." + "Clear filters" (resets chip, search, project, worker).

| Status (dot) | Stage labels | Subtitle examples | Action |
|---|---|---|---|
| Needs you (amber) | "Waiting for approval" | "Checks and review passed"; "Checks passed, tests were changed" | `Review diff` |
| Needs you (amber) | "Code, has a question" | "Agent asks how long to keep copies" | `Answer` |
| Failed (red) | "Tests, failed" | "Tests failed 3 times, agent stopped"; "Ran out of disk space" | `Open log` |
| Running (blue) | "Code, running", "Tests, running", "Visual test, running" | "Agent is writing code"; "Round 2 of 3" | `Watch` |
| Queued (gray) | "Not started" | "Starts when laptop is online"; "Starts when windows is free" | `Edit` |
| Done (green) | "All steps passed" | "PR 84 merged" | `Open PR` |

## 5. New task
Two columns: form card (flex `999 1 620px`) and sticky-less side panel (flex `1 1 290px`). Form sections are divided rows: left 150px title (600) + 13px hint, right content.
1. **Project** / "Only projects you can access": toggle buttons (height 38, project square; selected blue ring) + link "New project". Changing project resets repos, pipeline, steps and worker.
2. **Task** / "Plain words are fine": textarea 4 rows, "What should change, and why?"; input "Done when (optional)", "How will you know it works?"; button `Attach files`.
3. **Repositories** / "The agent works in these": search "Find in N repositories" only if >6; checkbox tiles (grid minmax 260px) "name ... from {branch}"; selected first, at least 4 shown; note "1 of 12 selected, 8 more in search". First repo preselected.
4. **Pipeline** (full width) / "Click a step to change it for this task": select `Default` | `Quick fix` | `UI change` (per project) + `Add step`.
   - Add row: "Insert after {step}:" `Agent`, `Check`, `Visual test`, `Review`; inserted after the selected step, never after Approve.
   - Horizontal strip of step buttons (min-width 104) joined by gray arrows: icon + name, sub-line = model / command / "You" / "To base branch"; if no chosen worker can run it: red border and "No worker".
   - Names: `Code, Tests, Visual test, Review, Approve, Pull request`. Default = Code, Tests, Review, Approve, Pull request; Quick fix drops Review; UI change adds Visual test before Review.
   - Editor panel (bg `#F4F6F9`, radius 8) for the selected step: `Move earlier`, `Move later`, `Remove` (not for Approve, Pull request or the only Code step). Fields: `Runs with` (Claude Code, Codex, Local Qwen; Code/Review/Visual), `Command` (Tests, mono; "No command" if empty), `Slots` (1 slot, 2 slots, Whole worker; not fixed steps), `If it fails` (Back to Code, once / up to 2 times / up to 3 times; Tests and Review).
   - Prompt textarea: "Extra instructions" ("Optional. Project rules and skills are added automatically"), "What to look for" ("Optional. For example: security, backward compatibility"), "What to check" ("Open the page, try the main flow, take screenshots").
   - "Secrets for this step": checkboxes; note "None by default. Only the steps you choose get them." / "The agent in this step can read them. Use test keys only." / (Tests) "This step runs code the agent wrote, so that code can read them. Use test keys only." / "This project has no secrets."
   - Fixed-step notes: Approve "You see the diff, changed tests and check results, then decide. This step is always on."; PR "Opens one pull request per changed repository, into the branch the work started from. Nothing is pushed to main."; Visual "Reports problems with screenshots. It does not block the task."
   - After edits: amber dot "Changed for this task only. The saved pipeline stays as it is." + `Undo changes`, `Save as new pipeline`.
   - Defaults: model Claude Code (Review: Codex); Tests 2 slots, 3 retries, project test command; others 1 slot, 2.
5. **Run** / "Defaults come from the project": `Worker` (Any suitable worker | each project worker); `If the worker disappears` (Ask me | Wait for it | Start over on another worker); `Time limit` (1 hour | **2 hours** | 4 hours | 8 hours); checkbox (on) "Suggest facts for project memory" + "Nothing is saved until you approve it".

**Side panel**: dot + title + text, full-width button (min-height 40), text link below.
| Condition (first match) | Dot, title | Text | Button / link |
|---|---|---|---|
| started | blue "Task created" | "Running on X." / "It is in the queue." | "Created" (disabled) / "Open Control room" |
| no description | gray "Describe the task" | "One sentence is enough to start." | "Start task" (disabled) / "Cancel" |
| no repo | gray "Pick a repository" | "The agent needs at least one." | "Start task" (disabled) / "Cancel" |
| a step has no worker | red "No worker can run {Step}" | "Change that step or the worker. Otherwise the task will wait there." | "Add to queue anyway" / "Cancel" |
| first step has a free worker | green "Starts right away" | "First step runs on X." | "Start task" / "Cancel" |
| otherwise | amber "Goes to the queue" | "Starts when X has a free slot." / "Waits for a worker." | "Add to queue" / "Cancel" |

Below: **Workers for the first step** ("{project} uses all workers" / "uses N selected workers"), each with `Free now` (green), `Busy, would wait` (amber), `No {model}`, `Too small`, `Offline` (gray), `Needs attention` (red). **Secrets** (only if granted): "{Step} gets A, B". **Your part**: "You approve the diff before a pull request is created. The agent can also stop and ask you something." A worker fits a step if it is up, has the model, has enough total slots, and (Visual test) has a browser.

## 6. New project
Same two-column layout.
- **Name** / "Shown in the task list": input "For example: payments" (max 360px).
- **Repositories** / "Sign in once, then tick what this project needs". Disconnected: `Connect GitHub` + "GitHub asks which repositories the farm may see. You can change that later." Connected: account select, green "Connected", `Disconnect`; bordered list: toolbar (select-all "All N" / "All shown", search "Find a repository", "Selected only"), 252px scroll area with rows (checkbox, name, "updated today/yesterday/3 days ago/last week/last month", base-branch select when ticked), empty "Nothing found.", footer "3 of 40 selected" + "Missing one? Change access on GitHub". Then "Add by URL, for other git servers" (rows: URL "git.example.com/team/repo", password "Access token", `Remove`) and checkbox (on) "Combine existing agent instructions" ("If a repository has .claude or .cursor, an agent merges them into one shared set and opens a pull request").
- **Collapsible rows** (min-height 52: title, current-value summary, `Change`/`Close`; body indented to 194px):

| Row | Controls | Default summary |
|---|---|---|
| Workers | radio "All workers" ("New workers join this project automatically") / "Only selected workers" ("Others stay hidden inside this project") + checklist with hints "4 slots, Claude Code, Codex" | "All workers, including ones you connect later" (empty: "None yet, tasks will wait") |
| People | "Admins see every project. Others see only what you allow here." Per person checkbox + `All project workers`/`Selected workers` + worker checkboxes | "Only you and other admins" / "You, Mark" |
| Pipelines | checkboxes Default, Quick fix, UI change (with step hints); select "Used by default" | "Default, Quick fix. New tasks use Default" |
| Rules and memory | radio "Farm database" ("Edit in the dashboard, every change is versioned") / "Git repository" ("Rules, skills, pipelines and memory live in a repository you own") + URL "github.com/you/project-knowledge" | "Kept in the farm database" |
| Environment | radio Console ("Terminal only: builds, linters, tests") / Browser ("Console plus a browser, screenshots and video") / Your Dockerfile ("Taken from the repository"); "Setup command" (`make deps`), "Start command" (`make dev`); "Leave empty and an agent will read the repositories and suggest commands for you to approve." | "Console, commands suggested by an agent" |
| Secrets | "Use test keys only. A value is never shown again after you save it, and each step gets only the secrets you choose for it." Name (`STRIPE_TEST_KEY`) + password "Value"; `Add secret` | "None" / "1 secret" |
| Limits | "Tasks at the same time" 1,2,**3**,5,10; "Time per task" 1,**2**,4,8 hours | "3 tasks at once, 2 h each" |

- **Side panel**: "Give the project a name" / "Then choose repositories." -> "Choose a repository" / "A project needs at least one." -> "Ready to create" / "3 repositories, all workers" (or "N of 5 workers"); button `Create project`, link `Cancel`. After: "Project created" / "An agent is reading the repositories.", disabled "Created", link "Create a task". **What happens next**: 1 "The server checks access to each repository." 2 "An agent reads them and suggests setup, start and test commands." 3 "You approve the suggestion, and the project is ready for tasks."

## 7. Differences from the written requirements
- Matches the requirements on counters, columns, filters, visual palette, New task defaults and New project sections. It covers only 3 of the 8 pages; no dark theme; no `J`/`K`/`Enter`, stale-data banner, delete confirm or notifications.
- Additions: actions `Answer` and `Open PR` (the requirements list four); presets `Quick fix`/`UI change`; `If it fails`; all three "worker disappears" options; `Add to queue anyway`; one PR per changed repo (answers part of an open question); visual test is non-blocking (open in the requirements).
- Workers and People rows start **open** in the mock (requirements: collapsed by default). Sample state also differs from stated defaults (Quick fix attached, one person ticked).
- Task-list segments show 4 steps (no Pull request) although the default pipeline has 5: decide which.
- Contradictions noted in the requirements: (1) limits and reset times are shown anyway; (2) exhausted retries = `Failed`, agent questions = `Needs you`; (4) all English; (5) "Save as new pipeline" has no role gating; (6) includes later-stage features; (10) no paused/draining status or pause control; (11) UI says "worker", "Connect worker". The other contradictions are not settled by the mock.
