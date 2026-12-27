# Agent Farm browser layer: Chromium and the Playwright command line on top of the
# worker's own runner image. Built by `farm-node setup --browser` as
# agent-farm-runner:<hash>-browser, where the hash covers the base image name and
# this file. {{BASE}} is replaced by the runner image of the worker.
# Needs a Debian or Ubuntu base with Node and npm (the bundled image has them).
# Proven on arm64 under the step limits (uid 1234, cap-drop ALL, no-new-privileges,
# 64 MB /dev/shm); Chromium runs without its own sandbox (PLAYWRIGHT_MCP_SANDBOX=false).
# The full Chromium is needed: --only-shell does not work with the CLI.
FROM {{BASE}}
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright \
    PLAYWRIGHT_MCP_BROWSER=chromium \
    PLAYWRIGHT_MCP_SANDBOX=false \
    PLAYWRIGHT_MCP_OUTPUT_DIR=/farm/out/browser
USER root
RUN npm install -g @playwright/cli@0.1.27 \
 && node "$(npm root -g)/@playwright/cli/node_modules/playwright-core/cli.js" install --with-deps chromium \
 && rm -rf /var/lib/apt/lists/* \
 && npm cache clean --force \
 && mkdir -p /opt/farm/browser \
 && cp "$(npm root -g)/@playwright/cli/skills/playwright-cli/SKILL.md" /opt/farm/browser/SKILL.md \
 && cp -r "$(npm root -g)/@playwright/cli/skills/playwright-cli/references" /opt/farm/browser/ \
 && chmod -R a+rX /ms-playwright /opt/farm
