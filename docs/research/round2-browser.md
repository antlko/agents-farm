# A browser for the test step (research for round 2)

Checked 2026-12-23 from code and documentation; **nothing was run**. **[E]** = stated by the source. **[U]** = not confirmed.

**Result.** Put Chromium into a runner image and drive it with `@playwright/cli` (headless, no sandbox). Microsoft says it uses fewer tokens than the MCP server. An app started in the same container is at `http://localhost:PORT`. Because of its size the browser belongs in an optional image variant.

## 1. What the farm has today [E]

- `backend/internal/node/container/runner.Dockerfile`: `node:24-bookworm-slim`, Claude Code 2.1.355, Codex 0.179.0, no browser. The tag is a hash of the file, so any edit forces a rebuild on every worker.
- Users can set their own `runner.image` (`docs/WORKER.md`).
- `node/runner/exec.go`: all capabilities dropped, no-new-privileges, non-root user, `HOME=/farm/home` per step, a network per step, 1024 pids, `/farm/out` writable.
- `node/runner/prepare.go`: the workspace is read-only only for reviewer and plan steps.
- Only PNG and JPEG files in `/farm/out/artifacts` reach the server, and today only from `agent` steps.

## 2. Playwright MCP

- [E] `@playwright/mcp` 0.0.88, Node 20 or newer, pins playwright `1.67.0-alpha-2026-12-17` (https://registry.npmjs.org/@playwright/mcp/latest).
- [E] Flags `--headless` (headed by default), `--isolated`, `--no-sandbox`, `--output-dir`, `--allowed-origins "a;b"`, `--blocked-origins`. The README says allowed-origins is **not a security boundary** and does not affect redirects (https://github.com/microsoft/playwright-mcp).
- [E] The default browser is branded `chrome`; pass `--browser chromium`. The sandbox is then off by default on Linux (https://github.com/microsoft/playwright/blob/main/packages/playwright-core/src/tools/mcp/config.ts).
- Claude: `--mcp-config /farm/in/mcp.json` next to the existing `--strict-mcp-config`:

  ```json
  {"mcpServers":{"playwright":{"command":"playwright-mcp","args":["--headless","--isolated","--no-sandbox","--browser","chromium","--output-dir","/farm/out/browser"]}}}
  ```

  [U] The binary name after a global install.
- Codex: `-c` overrides before the trailing `-`: `mcp_servers.playwright.command`, `.args`, `.default_tools_approval_mode="approve"`, `.required=true` ([E] keys, [U] a real run; https://learn.chatgpt.com/docs/extend/mcp.md). [U] https://github.com/openai/codex/issues/24135 reports MCP calls cancelled in `codex exec` and `-c` servers not registering in 0.130; later comments say approve mode works in 0.169. [E for main, U for 0.179.0] With approval `never` and the sandbox off, MCP prompts are approved automatically (https://github.com/openai/codex/blob/main/codex-rs/codex-mcp/src/mcp/mod.rs).

## 3. Without MCP

- [E] `@playwright/cli` 0.1.27, binary `playwright-cli`, headless by default, in-memory profile, the same playwright pin (https://registry.npmjs.org/@playwright/cli/latest).
- [E, vendor claim] More token-efficient than MCP; MCP suits long exploratory sessions. No figures are given (https://github.com/microsoft/playwright-cli).
- [E] `playwright-cli install --skills` writes to `.agents/skills`, `--skills=claude` to `.claude/skills`; `--global` installs under HOME. Output goes to `.playwright-cli` in the working directory by default. Both would end up in a diff, so install the skill globally and send output outside `/workspace`.
- [U] `PLAYWRIGHT_MCP_BROWSER=chromium`, `PLAYWRIGHT_MCP_SANDBOX=false`, `PLAYWRIGHT_MCP_OUTPUT_DIR=/farm/out/browser`. The README lists the first two; none was tried.
- A plain node script (`chromium.launch()`) is cheapest for a fixed check (the researcher's judgement).

## 4. Chromium in the container

- [E] Debian 12 and 13 on x86-64 and arm64 are supported (https://playwright.dev/docs/intro).
- [E] `npx playwright install --with-deps chromium`; `--only-shell` installs only the headless shell (https://playwright.dev/docs/browsers).
- [E] Debian 12 libraries: libasound2 libatk-bridge2.0-0 libatk1.0-0 libatspi2.0-0 libcairo2 libcups2 libdbus-1-3 libdrm2 libgbm1 libglib2.0-0 libnspr4 libnss3 libpango-1.0-0 libx11-6 libxcb1 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxkbcommon0 libxrandr2, plus xvfb and fonts (https://github.com/microsoft/playwright/blob/main/packages/playwright-core/src/server/registry/nativeDeps.ts).
- [U] Size: about 281 MB for Chromium alone; estimated 500 to 800 MB added to the image.
- Install at build time with `ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright`, readable by any uid. The default is under HOME, which is a mount.
- Install the browser with the playwright version bundled in the CLI package, not `playwright@latest` (1.66.1). [U] What a mismatch does.
- [E] The Chromium sandbox needs a seccomp profile that allows user namespaces (https://playwright.dev/docs/docker), so there is no sandbox here. `chromiumSandbox` is false by default (https://playwright.dev/docs/api/class-browsertype).
- [U] Headless with `--no-sandbox` under cap-drop ALL and no-new-privileges should work. **Smoke-test on both architectures.**
- [E] Playwright passes `--disable-dev-shm-usage` by default (https://github.com/microsoft/playwright/blob/main/packages/playwright-core/src/server/chromium/chromiumSwitches.ts). Do not add `--ipc=host`.
- [E] Official images `mcr.microsoft.com/playwright:v1.66.0-noble`, `-jammy`, `-resolute` lack the farm's tools, run as root by default, and 1.66 does not match the 1.67 alpha pin. [U] arm64 and 1.67 tags.

## 5. The app in the same container (analysis, untested)

- The same network namespace works. The agent can also reach external sites.
- Start the server in the background with its output redirected, then poll the port. Use `127.0.0.1` if `localhost` resolves to `::1`.
- App, Chromium and agent share the step's CPUs, memory and 1024 pids.
- There is no `docker.sock`, so an app that needs compose services needs an external instance or an in-container substitute.
- Browser tests need a writable workspace.

## 6. Recommendation

1. Pinned `@playwright/cli` and Chromium in an **optional variant** of the runner image. MCP only if exploratory sessions turn out to need it.
2. Do not loosen seccomp or capabilities, and do not switch the base to the Playwright image.
3. Without a sandbox a hostile page could take over the step container, which holds the agent's credential and the step's secrets. Limit tests to sites you trust.

## Trial

Run 2026-12-23 on arm64 (Apple Silicon, Docker 27.5.1, native linux/arm64). **x86-64 is untested.** Base: `agent-farm-runner:c320e81bc7f3` (the current runner image); the repository was not changed.

**Result: PROVEN.** Chromium started, opened a page served in the same container, clicked a button, read the new text and saved a 1280x720 PNG, under the step's real limits.

Dockerfile used (build 104 to 136 s, image `farm-browser-trial:1`):

```dockerfile
FROM agent-farm-runner:c320e81bc7f3
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright PLAYWRIGHT_MCP_BROWSER=chromium PLAYWRIGHT_MCP_SANDBOX=false PLAYWRIGHT_MCP_OUTPUT_DIR=/farm/out/browser
USER root
RUN npm install -g @playwright/cli@0.1.27 \
 && node "$(npm root -g)/@playwright/cli/node_modules/playwright-core/cli.js" install --with-deps chromium \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /opt/farm/browser \
 && cp "$(npm root -g)/@playwright/cli/skills/playwright-cli/SKILL.md" /opt/farm/browser/SKILL.md \
 && cp -r "$(npm root -g)/@playwright/cli/skills/playwright-cli/references" /opt/farm/browser/ \
 && chmod -R a+rX /ms-playwright /opt/farm
```

Run limits: `docker run --rm --init --user 1234:1234 -e HOME=/farm/home --tmpfs /tmp --tmpfs /farm/home:uid=1234,gid=1234,mode=1777 --cpus 2 --memory 4096m --memory-swap 4096m --pids-limit 1024 --cap-drop ALL --security-opt no-new-privileges -v <out>:/farm/out <image> ...`. No `--shm-size` (the worker sets none): `/dev/shm` is Docker's default 64 MB and was enough. No `--ipc=host`, no seccomp change.

Commands inside the container (started from `/tmp`, not `/workspace`):

```sh
python3 -m http.server 8123 --bind 127.0.0.1 >/tmp/srv.log 2>&1 &
playwright-cli open http://127.0.0.1:8123/
playwright-cli click "#b"                       # a CSS selector or a ref from `snapshot`
playwright-cli eval "document.getElementById('t').textContent"   # printed "Clicked ok"
playwright-cli snapshot                         # accessibility tree with refs
playwright-cli screenshot --filename=/farm/out/artifacts/page.png
playwright-cli close
```

Facts:
- Versions: `@playwright/cli` 0.1.27; bundled playwright `1.67.0-alpha-2026-12-17`; browser build chromium-1259.
- The package nests its own `playwright-core`; the browser is installed with that copy's `cli.js` (`install --with-deps chromium`), so versions match. There is no `playwright` binary on PATH. `playwright-cli install-browser` also exists.
- **`--only-shell` does not work**: `open` wants the full `chromium-1259/chrome-linux-arm64/chrome` and fails with "Browser chrome-for-testing is not installed". Install full Chromium. The install also adds the headless shell and ffmpeg.
- Size: image 2.76 GB against 1.66 GB for the base, so about **+1.1 GB** uncompressed (`/ms-playwright` 709 MB; the rest is apt libraries, fonts and xvfb). The 0.5 to 0.8 GB in the setup text is too low.
- Flags needed: none on the command line. The env `PLAYWRIGHT_MCP_SANDBOX=false` and `PLAYWRIGHT_MCP_BROWSER=chromium` are set in the image; they were not tested separately, so the "sandbox" env stays unproven as the only reason it works.
- One warm run (open, click, eval, snapshot, screenshot, close) took 17 s wall time including container start.
- The CLI keeps a background daemon per session (name `default`); `close` ends it. With `HOME` as a tmpfs/mount nothing is written to `/workspace`.
- Every command writes files into `PLAYWRIGHT_MCP_OUTPUT_DIR` (`/farm/out/browser`): console logs and snapshot `.yml`. Only PNG/JPEG in `/farm/out/artifacts` reach the server, so the tester prompt must say: save screenshots with `--filename=/farm/out/artifacts/<name>.png`.
- Relative paths printed by the CLI are relative to its cwd (`../farm/out/...` from `/tmp`); harmless.
- A page without a favicon logs one console error (404). The tester prompt should say to ignore it.
- `SKILL.md` and `references/` are in the package under `skills/playwright-cli/`; copying them to `/opt/farm/browser` works. Their `allowed-tools` header is for Claude Code only.
