# Agent Farm OpenCode layer: the OpenCode agent program on top of the worker's own
# runner image (or its browser image). Built by `farm-node setup` only when a
# profile uses the opencode harness, as agent-farm-runner:<hash>-opencode; the
# hash covers the base image name and this file. {{BASE}} is replaced by the image
# of the worker. The package is @opencode/cli (2.x); "opencode-ai" is the old 1.x.
# The version is pinned: keep it equal to harness.OpenCodeVersion.
FROM {{BASE}}
ARG OPENCODE_VERSION=2.6.7
ENV NPM_CONFIG_UPDATE_NOTIFIER=false
USER root
RUN npm install -g @opencode/cli@${OPENCODE_VERSION} \
 && npm cache clean --force \
 && opencode --version
