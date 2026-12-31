#!/usr/bin/env bash
# End-to-end run of the whole farm on this machine (make e2e).
#
# Builds the server image, starts it with Postgres through Docker Compose as a
# throwaway project (farm-e2e-<pid>), installs TWO workers through the real
# /install.sh, and drives thirty-two scenarios through the same HTTP API the
# dashboard uses. The "agent" is a shell script (test/e2e/agent.sh), so no real
# claude or codex is started and no network account is needed. Everything is
# removed at the end.
#
#   make e2e                       all scenarios
#   E2E_ONLY="1 5" make e2e        only these scenarios
#   E2E_KEEP=1 make e2e            leave the stack and temp files running for debugging
#   E2E_TMP=/some/dir make e2e     where to put temp files (must be shared with Docker)
#
# Needs: docker (running), git, curl, jq, openssl, zip, unzip. The server image builds all
# binaries itself, so no Go or Node is needed here, except for scenarios 28, 29 and 30 (the LLM node on Strata, and on Ollama and a plain OpenAI-compatible
# server; a model machine per pipeline step), which build farm-llm and a fake model server (test/e2e/fakestrata.go, test/e2e/fakeollama.go) with the Go on this machine. The first run needs the
# internet to build a 20 MB alpine + git image (farm-e2e-runner:1, kept as a cache).
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PROJECT="farm-e2e-$$"
TAG="e2e-$$"
RUNNER_IMAGE="${E2E_RUNNER_IMAGE:-farm-e2e-runner:1}"
ONLY="${E2E_ONLY:-1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30 31 32}"
LEASE=15

# ---------- output helpers ----------
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then R=$'\033[31m'; G=$'\033[32m'; B=$'\033[1m'; Z=$'\033[0m'; else R=""; G=""; B=""; Z=""; fi
say() { printf '%s\n' "$*"; }
note() { printf '    %s\n' "$*"; }
die() { printf '%s    FAIL: %s%s\n' "$R" "$*" "$Z" >&2; exit 1; }

# ---------- prerequisites ----------
for t in docker git curl jq openssl zip unzip; do
  command -v "$t" >/dev/null 2>&1 || { echo "Missing tool: $t. Install it and run again." >&2; exit 2; }
done
docker info >/dev/null 2>&1 || { echo "Docker is not running. Start Docker Desktop (or the Docker service) and run again." >&2; exit 2; }

# ---------- temp area (must be a path Docker can bind-mount) ----------
TMPBASE="${E2E_TMP:-/tmp}"
ROOT="$(mktemp -d "${TMPBASE%/}/farm-e2e.XXXXXX")" || exit 2
ROOT="$(cd "$ROOT" && pwd -P)"
mkdir -p "$ROOT/bin" "$ROOT/home-a" "$ROOT/home-b"

STARTED_STACK=0
CLEANED=0
cleanup() {
  [ "$CLEANED" = 1 ] && return
  CLEANED=1
  if [ "${E2E_KEEP:-}" = 1 ]; then
    say "E2E_KEEP=1: leaving project $PROJECT and $ROOT in place."
    say "  stop workers: kill \$(cat $ROOT/pid-a $ROOT/pid-b 2>/dev/null)"
    say "  remove stack: docker compose -p $PROJECT --env-file $ROOT/compose.env down -v   (then rm -rf $ROOT)"
    return
  fi
  for f in "$ROOT"/pid-*; do [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null; done
  # only containers and networks that belong to our own worker homes
  docker ps -a --filter "label=farm.home" --format '{{.ID}} {{.Label "farm.home"}}' 2>/dev/null |
    while read -r id home; do case "$home" in "$ROOT"/*) docker rm -f "$id" >/dev/null 2>&1 ;; esac; done
  docker network ls --filter "label=farm.home" --format '{{.ID}} {{.Label "farm.home"}}' 2>/dev/null |
    while read -r id home; do case "$home" in "$ROOT"/*) docker network rm "$id" >/dev/null 2>&1 ;; esac; done
  if [ "$STARTED_STACK" = 1 ]; then
    docker compose -p "$PROJECT" --env-file "$ROOT/compose.env" -f "$REPO/docker-compose.yml" down -v --remove-orphans >/dev/null 2>&1
    docker rmi "agent-farm:$TAG" >/dev/null 2>&1
  fi
  rm -rf "$ROOT"
}
diagnostics() {
  say ""
  say "---- diagnostics (last lines) ----"
  if [ "$STARTED_STACK" = 1 ]; then
    say "server log:"; docker compose -p "$PROJECT" --env-file "$ROOT/compose.env" -f "$REPO/docker-compose.yml" logs --no-color --tail 30 server 2>&1 | sed 's/^/  /'
  fi
  for w in a b; do
    f="$ROOT/home-$w/.farm-node/logs/node.log"
    [ -f "$f" ] && { say "worker $w log:"; tail -n 20 "$f" | sed 's/^/  /'; }
  done
}
trap 'rc=$?; if [ "$rc" != 0 ] && [ "${E2E_KEEP:-}" != 1 ]; then diagnostics; fi; cleanup; exit $rc' EXIT
trap 'exit 130' INT TERM

# ---------- HTTP helpers (same calls the dashboard makes) ----------
JAR="$ROOT/cookies"
LAST="$ROOT/last.body"
LAST_CODE=""
# api METHOD PATH [JSON]: body in $LAST, status in $LAST_CODE. Never fails the script.
api() {
  local m="$1" p="$2" b="${3:-}"
  if [ -n "$b" ]; then
    LAST_CODE="$(curl -sS -o "$LAST" -w '%{http_code}' -X "$m" -b "$JAR" -c "$JAR" -H "Origin: $URL" -H 'Content-Type: application/json' --data "$b" "$URL$p")"
  else
    LAST_CODE="$(curl -sS -o "$LAST" -w '%{http_code}' -X "$m" -b "$JAR" -c "$JAR" -H "Origin: $URL" "$URL$p")"
  fi
}
# api_ok METHOD PATH [JSON]: like api, but dies unless 2xx. Prints the body.
api_ok() {
  api "$@"
  case "$LAST_CODE" in 2*) cat "$LAST" ;; *) die "$1 $2 answered $LAST_CODE: $(head -c 400 "$LAST")" ;; esac
}
wait_until() { # SECONDS "what" cmd...
  local t="$1" what="$2"; shift 2
  local end=$((SECONDS + t))
  while ! "$@" >/dev/null 2>&1; do
    [ "$SECONDS" -ge "$end" ] && die "timed out after ${t}s waiting for: $what"
    sleep 0.5
  done
}

# ---------- farm helpers ----------
task_json() { api_ok GET "/api/tasks/$1"; }
task_status() { task_json "$1" | jq -r '.status'; }
task_reason() { task_json "$1" | jq -r '.human_reason // ""'; }
# in_state ID STATUS [REASON]
in_state() {
  local j; j="$(task_json "$1")" || return 1
  [ "$(printf '%s' "$j" | jq -r .status)" = "$2" ] || return 1
  [ -z "${3:-}" ] || [ "$(printf '%s' "$j" | jq -r '.human_reason // ""')" = "$3" ]
}
wait_state() { wait_until "${4:-120}" "task $1 to be $2${3:+/$3}" in_state "$1" "$2" "${3:-}"; }
step_id() { task_json "$1" | jq -r --arg k "$2" '.steps[] | select(.key==$k) | .id'; }
step_field() { task_json "$1" | jq -r --arg k "$2" ".steps[] | select(.key==\$k) | $3"; }
# step_log TASK KEY [ATTEMPT]
step_log() {
  local sid; sid="$(step_id "$1" "$2")"
  # agent-step logs mark every record with U+001E and a kind letter: show the plain text
  curl -sS -b "$JAR" -H "Origin: $URL" "$URL/api/tasks/$1/steps/$sid/log${3:+?attempt=$3}" | sed "s/$(printf '\036')[a-z] //"
}
# raw_log TASK KEY: the log exactly as stored (with the markers)
raw_log() {
  local sid; sid="$(step_id "$1" "$2")"
  curl -sS -b "$JAR" -H "Origin: $URL" "$URL/api/tasks/$1/steps/$sid/log"
}
log_has() { step_log "$1" "$2" "${4:-}" | grep -q -- "$3"; }
worker_id() { api_ok GET /api/workers | jq -r --arg n "$1" '(if type=="array" then . else .items end)[] | select(.name==$n) | .id'; }
worker_json() { api_ok GET "/api/workers/$(worker_id "$1")"; }
new_task() { # PROJECT_ID REPO_ID PIPELINE "description"   -> prints task id
  local body
  body="$(jq -n --argjson p "$1" --argjson r "$2" --arg pl "$3" --arg d "$4" \
    '{project_id:$p, repository_id:$r, pipeline_name:$pl, description:$d, done_when:"the e2e script is happy"}')"
  api_ok POST /api/tasks "$body" | jq -r .id
}
# branch_ref TASK: the farm/task-N-... branch in the bare repository, if any
branches() { git --git-dir="$REMOTE" for-each-ref --format='%(refname:short)' 'refs/heads/farm/'; }
branch_of() { branches | grep "^farm/task-$1-" | head -1; }

# whose worker (name) runs or ran the task's step
task_worker() { task_json "$1" | jq -r '.worker.name // ""'; }
pid_file() { printf '%s/pid-%s' "$ROOT" "$1"; }
home_of() { printf '%s/home-%s/.farm-node' "$ROOT" "$1"; }
start_node() { # a|b
  local w="$1"
  ( cd "$ROOT" || exit 1
    HOME="$ROOT/home-$w" FARM_NODE_HOME="$(home_of "$w")" DOCKER_HOST="$DOCKER_HOST_VALUE" \
      nohup "$ROOT/home-$w/.local/bin/farm-node" run >>"$ROOT/node-$w.out" 2>&1 </dev/null &
    echo $! >"$(pid_file "$w")" )
}
kill_node() { kill -9 "$(cat "$(pid_file "$1")")" 2>/dev/null; rm -f "$(pid_file "$1")"; }
node_cli() { # a|b args...
  local w="$1"; shift
  HOME="$ROOT/home-$w" FARM_NODE_HOME="$(home_of "$w")" DOCKER_HOST="$DOCKER_HOST_VALUE" NO_COLOR=1 "$ROOT/home-$w/.local/bin/farm-node" "$@"
}
worker_online() { local s; s="$(worker_json "$1" | jq -r .status)"; [ "$s" != offline ] && [ -n "$s" ]; }

# =====================================================================
# Stack
# =====================================================================
say "${B}Agent Farm end-to-end run${Z}  (project $PROJECT, temp dir $ROOT)"

# pick a free port on 127.0.0.1
PORT=""
for _ in $(seq 1 50); do
  p=$((20000 + RANDOM % 20000))
  if ! curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$p/"; then PORT="$p"; break; fi
done
[ -n "$PORT" ] || { echo "Could not find a free port." >&2; exit 2; }
URL="http://127.0.0.1:$PORT"
SETUP_CODE="e2e-$(openssl rand -hex 8)"
ADMIN_EMAIL="e2e@example.com"
ADMIN_PASSWORD="e2e-password-$(openssl rand -hex 6)"
SECRET_VALUE="sk_test_e2e_$(openssl rand -hex 10)"

# an explicit env file keeps a developer's own .env out of the run
cat >"$ROOT/compose.env" <<ENV
PUBLIC_URL=$URL
MASTER_KEY=$(openssl rand -base64 32)
POSTGRES_PASSWORD=$(openssl rand -hex 12)
ADMIN_SETUP_TOKEN=$SETUP_CODE
HOST_PORT=$PORT
LEASE_SECONDS=$LEASE
APP_TAG=$TAG
ENV
chmod 600 "$ROOT/compose.env"
compose() { docker compose -p "$PROJECT" --env-file "$ROOT/compose.env" -f "$REPO/docker-compose.yml" "$@"; }

say "Building the server image (the first build takes a few minutes) ..."
STARTED_STACK=1
compose build server >"$ROOT/build.log" 2>&1 || { tail -n 30 "$ROOT/build.log"; die "docker compose build failed"; }
compose up -d --wait >"$ROOT/up.log" 2>&1 || { tail -n 30 "$ROOT/up.log"; die "docker compose up failed"; }
say "Server is up at $URL"

# a small image with sh and git for the steps (the bundled runner image is big and needs the internet)
if ! docker image inspect "$RUNNER_IMAGE" >/dev/null 2>&1; then
  say "Building the small runner image $RUNNER_IMAGE (needs the internet once) ..."
  printf 'FROM alpine:3\nRUN apk add --no-cache git\n' | docker build -q -t "$RUNNER_IMAGE" -f - "$ROOT/bin" >/dev/null || { die "could not build $RUNNER_IMAGE"; }
fi

# the docker CLI under a separate HOME would lose its context: point it at the real daemon (no credentials are read)
DOCKER_HOST_VALUE="${DOCKER_HOST:-$(docker context inspect --format '{{.Endpoints.docker.Host}}' 2>/dev/null)}"
[ -n "$DOCKER_HOST_VALUE" ] || { die "could not find the Docker daemon address"; }

# the repository the farm works on: a local bare repository
REMOTE="$ROOT/remote.git"
git init -q --bare -b main "$REMOTE"
seed="$ROOT/seed"
git init -q -b main "$seed"
( cd "$seed" && printf '# e2e repo\n' >README.md && git add . &&
  git -c user.name=e2e -c user.email=e2e@example.com commit -q -m "initial" && git push -q "$REMOTE" main )
MAIN_SHA="$(git --git-dir="$REMOTE" rev-parse refs/heads/main)"

# a repository with a skill, a helper and a link to /etc/passwd, for "Set up project" (scenario 16)
REMOTE16="$ROOT/remote16.git"
git init -q --bare -b main "$REMOTE16"
seed16="$ROOT/seed16"
git init -q -b main "$seed16"
( cd "$seed16" && printf '# setup repo\n' >README.md && mkdir -p .claude/skills/deploy .claude/agents &&
  printf -- '---\nname: deploy\ndescription: How to deploy the e2e site\n---\nRun ./deploy.sh and wait.\n' >.claude/skills/deploy/SKILL.md &&
  printf -- '---\nname: db-expert\ndescription: Call it for questions about the database\ntools: Read, Grep\nmodel: inherit\n---\nYou know the database well.\n' >.claude/agents/db-expert.md &&
  ln -s /etc/passwd AGENTS.md && git add . &&
  git -c user.name=e2e -c user.email=e2e@example.com commit -q -m "initial" && git push -q "$REMOTE16" main )
MAIN16_SHA="$(git --git-dir="$REMOTE16" rev-parse refs/heads/main)"

# =====================================================================
# Setup: dashboard checks, admin, two workers, project, pipelines
# =====================================================================
setup_failed() { say "${R}Setup failed: $*${Z}" >&2; exit 3; }
sdie() { setup_failed "$*"; }

say "Checking the dashboard, health and installer ..."
curl -fsS "$URL/healthz" >/dev/null || sdie "/healthz"
curl -fsS "$URL/" | grep -q '<div id="root"' || sdie "GET / did not return the dashboard (is the dashboard built into the image?)"
asset="$(curl -fsS "$URL/" | grep -o '/assets/[^"]*\.js' | head -1)"
[ -n "$asset" ] && curl -fsS -o /dev/null "$URL$asset" || sdie "the dashboard page points to a script that is not served ($asset)"
curl -fsS "$URL/install.sh" | grep -q "SERVER='$URL'" || sdie "/install.sh does not carry PUBLIC_URL"
curl -fsS "$URL/dl/SHA256SUMS" | grep -c 'farm-node-' | grep -q '^4$' || sdie "/dl/SHA256SUMS does not list the four node binaries"
for t in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64; do
  curl -fsS -o /dev/null "$URL/dl/farm-node-$t" || sdie "/dl/farm-node-$t missing"
done
api GET /api/session; [ "$(jq -r .state "$LAST")" = setup ] || sdie "fresh server should be in state 'setup'"

say "Creating the admin account ..."
api_ok POST /api/setup "$(jq -n --arg c "$SETUP_CODE" --arg e "$ADMIN_EMAIL" --arg p "$ADMIN_PASSWORD" '{setup_code:$c,email:$e,name:"E2E",password:$p}')" >/dev/null
api GET /api/session; [ "$(jq -r .state "$LAST")" = signed_in ] || sdie "not signed in after setup"

# install_worker a|b NAME SLOTS: the real command from the dashboard, with flags that skip every question
install_worker() {
  local w="$1" name="$2" slots="$3" tok
  tok="$(api_ok POST /api/worker-tokens | jq -r .token)"
  mkdir -p "$ROOT/home-$w"
  curl -fsSL "$URL/install.sh" |
    env HOME="$ROOT/home-$w" FARM_NODE_HOME="$(home_of "$w")" DOCKER_HOST="$DOCKER_HOST_VALUE" NO_COLOR=1 \
      sh -s -- --token "$tok" --yes --no-service --name "$name" --slots "$slots" --min-free-disk-gb 1 \
        --agents "demo=$REPO/test/e2e/agent.sh" --allow-local-repos --runner-image "$RUNNER_IMAGE" \
      >"$ROOT/install-$w.log" 2>&1 || { tail -n 25 "$ROOT/install-$w.log"; sdie "install.sh / setup failed for worker $name"; }
  [ -x "$ROOT/home-$w/.local/bin/farm-node" ] || sdie "install.sh did not install farm-node"
  start_node "$w"
}
say "Installing worker e2e-a (2 slots) and e2e-b (1 slot) through /install.sh ..."
install_worker a e2e-a 2
install_worker b e2e-b 1
# updating without a token: the same installer replaces the program and, with no service, says so
curl -fsSL "$URL/install.sh" | env HOME="$ROOT/home-a" FARM_NODE_HOME="$(home_of a)" DOCKER_HOST="$DOCKER_HOST_VALUE" sh >"$ROOT/update-a.log" 2>&1 ||
  { cat "$ROOT/update-a.log"; sdie "install.sh without a token failed"; }
grep -q 'No worker service is installed' "$ROOT/update-a.log" || { cat "$ROOT/update-a.log"; sdie "install.sh update path did not report the missing service"; }
node_cli a version | grep -q . || sdie "farm-node version printed nothing"
out="$(node_cli a status --json 2>&1 || true)"; printf '%s' "$out" | jq -e . >/dev/null || sdie "farm-node status --json is not JSON: $out"
out="$(node_cli a doctor --json 2>&1 || true)"; printf '%s' "$out" | jq -e . >/dev/null || sdie "farm-node doctor --json is not JSON: $out"
wait_until 60 "worker e2e-a online" worker_online e2e-a
wait_until 60 "worker e2e-b online" worker_online e2e-b
say "Both workers are online."

# ---- pipelines (YAML exactly as a user would paste it in the dashboard) ----
mkpipe() { # YAML
  api_ok POST /api/pipelines "$(jq -n --arg y "$1" '{yaml:$y}')" >/dev/null
}
mkpipe 'name: E2E Full
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo}
  - id: test
    type: check
    run: |
      test "$(cat feature.txt)" = fixed || { echo "feature.txt is not fixed yet"; exit 1; }
    on_fail: {goto: code, max: 3}
  - {id: review, type: reviewer, profile: demo, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Quick
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Ask
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo, asks: once}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Retry
on_node_lost: retry
steps:
  - {id: code, type: agent, profile: demo}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Secret
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo, secrets: [E2E_SECRET]}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Whole
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo, slots: all}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'

mkpipe 'name: E2E Plan
on_node_lost: ask
steps:
  - {id: plan, type: plan, profile: demo, asks: once}
  - {id: code, type: agent, profile: demo}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Multi
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo, secrets: [E2E_SECRET]}
  - id: test
    type: check
    run: |
      echo "check line 1"
      echo "check secret is $E2E_SECRET"
      test -f s11-fixed.txt
      echo "check line 3"
    on_fail: {goto: code, max: 2}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Model
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo, model: e2e-model-1, effort: high, skills: [e2e-skill], subagents: [researcher]}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
# a test with a script and a prompt (scenario 17): the script fails until feature.txt is fixed, then it starts a
# web server that the tester asks for its page. A background server must outlive the script.
mkpipe 'name: E2E Test
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo}
  - id: look
    type: check
    name: Look at the site
    run: |
      test "$(cat feature.txt)" = fixed || { echo "feature.txt is not fixed yet"; exit 3; }
      ( while true; do printf "HTTP/1.0 200 OK\r\n\r\nhello from the e2e site\n" | nc -l -p 18099 >/dev/null 2>&1; done ) >/dev/null 2>&1 &
      sleep 1
      echo "site started"
    profile: demo
    prompt: |
      Open http://127.0.0.1:18099 and check that it greets you.
    on_fail: {goto: code, max: 3}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
# the same test, but it only reports (scenario 18)
mkpipe 'name: E2E Look
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo}
  - id: look
    type: check
    name: Look at the site
    run: |
      ( while true; do printf "HTTP/1.0 200 OK\r\n\r\nhello from the e2e site\n" | nc -l -p 18099 >/dev/null 2>&1; done ) >/dev/null 2>&1 &
      sleep 1
      echo "site started"
    profile: demo
    prompt: |
      Open http://127.0.0.1:18099 and check that it greets you.
    blocking: false
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'

# a check that reaches a service the worker starts for it (scenario 31)
mkpipe 'name: E2E Services
on_node_lost: ask
steps:
  - id: look
    type: check
    name: Reach the database
    run: |
      nc -z postgres 5432 && echo "reached-postgres"
      echo "url=$DATABASE_URL"
      echo "pw=$FARM_PASSWORD"
'

# pipelines that are not "code, approval, pull request" (scenarios 22 to 27)
mkpipe 'name: E2E Research
on_node_lost: ask
steps:
  - {id: research, type: agent, component: analyst, profile: demo}
'
mkpipe 'name: E2E Push
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo}
  - {id: pr, type: pull_request}
'
mkpipe 'name: E2E Patch
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo}
  - {id: test, type: check, run: "test -f docs/s24.txt"}
'
mkpipe 'name: E2E Two approvals
on_node_lost: ask
steps:
  - {id: plan, type: plan, profile: demo}
  - {id: agree, type: approval}
  - {id: code, type: agent, profile: demo}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'

# ---- projects ----
proj_body() { # NAME WORKER_IDS_JSON [REMOTE]
  jq -n --arg n "$1" --arg u "file://${3:-$REMOTE}" --arg sv "$SECRET_VALUE" --argjson w "$2" \
    '{name:$n, instructions:"This is an end-to-end test project.", all_workers:($w|length==0), worker_ids:$w, max_tasks:10,
      repositories:[{url:$u, base_branch:"main", token:""}], secrets:[{name:"E2E_SECRET", value:$sv}]}'
}
PROJ_JSON="$(api_ok POST /api/projects "$(proj_body e2e '[]')")"
PROJ="$(printf '%s' "$PROJ_JSON" | jq -r .id)"
REPO_ID="$(printf '%s' "$PROJ_JSON" | jq -r '.repositories[0].id')"
WID_A="$(worker_id e2e-a)"
SOLO_JSON="$(api_ok POST /api/projects "$(proj_body e2e-solo "[$WID_A]")")"
SOLO="$(printf '%s' "$SOLO_JSON" | jq -r .id)"
SOLO_REPO="$(printf '%s' "$SOLO_JSON" | jq -r '.repositories[0].id')"
WID_B="$(worker_id e2e-b)"
SOLOB_JSON="$(api_ok POST /api/projects "$(proj_body e2e-solo-b "[$WID_B]")")"
SOLOB="$(printf '%s' "$SOLOB_JSON" | jq -r .id)"
SOLOB_REPO="$(printf '%s' "$SOLOB_JSON" | jq -r '.repositories[0].id')"
# a project with a multi-line setup script that may use the secret
S11_JSON="$(api_ok POST /api/projects "$(proj_body e2e-setup '[]' | jq --arg s 'echo "setup line 1"
echo "setup secret is $E2E_SECRET"
echo ready >/tmp/e2e-setup-marker' '. + {setup_script:$s, setup_secrets:["E2E_SECRET"]}')")"
S11="$(printf '%s' "$S11_JSON" | jq -r .id)"
S11_REPO="$(printf '%s' "$S11_JSON" | jq -r '.repositories[0].id')"
# a project of its own for the memory scenario, and one for "Set up project"
S15_JSON="$(api_ok POST /api/projects "$(proj_body e2e-memory '[]')")"
S15="$(printf '%s' "$S15_JSON" | jq -r .id)"
S15_REPO="$(printf '%s' "$S15_JSON" | jq -r '.repositories[0].id')"
S16_JSON="$(api_ok POST /api/projects "$(proj_body e2e-functions '[]' "$REMOTE16")")"
S16="$(printf '%s' "$S16_JSON" | jq -r .id)"
S16_REPO="$(printf '%s' "$S16_JSON" | jq -r '.repositories[0].id')"
say "Ready: projects #$PROJ, #$SOLO, #$SOLOB, #$S11, #$S15 and #$S16, their pipelines, workers e2e-a and e2e-b."
say ""
# =====================================================================
# Scenarios. Each runs in a subshell with `set -e`; `die` fails it.
# =====================================================================
expect_eq() { [ "$2" = "$3" ] || die "$1: expected '$3' but got '$2'"; note "ok: $1"; }
approve() { # TASK
  local sha; sha="$(task_json "$1" | jq -r '.patch_sha256 // ""')"
  api_ok POST "/api/tasks/$1/approve" "$(jq -n --arg s "$sha" '{patch_sha256:$s}')" >/dev/null
}
cancel_task() { api POST "/api/tasks/$1/cancel" '{}'; }
queued_text() { task_json "$1" | jq -r '.queue_reason // ""'; }
node_containers() { # a|b -> container ids of this worker's steps
  docker ps -aq --filter "label=farm.home=$(home_of "$1")"
}
no_containers() { [ -z "$(node_containers "$1")" ]; }

scenario_1() {
  local id
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Full" "[e2e:s1] Make feature.txt say fixed")"
  note "task #$id: check fails once, review rejects once"
  wait_state "$id" needs_human approval 240
  expect_eq "check rounds used" "$(step_field "$id" test .loops_used)" 1
  expect_eq "review rounds used" "$(step_field "$id" review .loops_used)" 1
  expect_eq "code ran three times" "$(step_field "$id" code .attempt)" 3
  [ -z "$(branch_of "$id")" ] || die "a branch exists before approval"
  api_ok GET "/api/tasks/$id/diff" | jq -e '[.files[].path] | (index("feature.txt") != null) and (index("CHANGELOG.md") != null)' >/dev/null || die "diff lacks feature.txt or CHANGELOG.md"
  note "ok: diff shows feature.txt and CHANGELOG.md"
  approve "$id"
  wait_state "$id" completed "" 60
  local br; br="$(branch_of "$id")"
  [ -n "$br" ] || die "no farm/task-$id-* branch in the bare repository"
  expect_eq "feature.txt on the branch" "$(git --git-dir="$REMOTE" show "$br:feature.txt")" fixed
  git --git-dir="$REMOTE" show "$br:CHANGELOG.md" | grep -q 'added the feature' || die "CHANGELOG.md missing on the branch"
  expect_eq "main is unchanged" "$(git --git-dir="$REMOTE" rev-parse refs/heads/main)" "$MAIN_SHA"
  expect_eq "commit author" "$(git --git-dir="$REMOTE" log -1 --format=%an "$br")" "Agent Farm"
  expect_eq "branch name reported" "$(task_json "$id" | jq -r .branch)" "$br"
}

scenario_2() {
  local id sha
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s2] Approve at once")"
  wait_state "$id" needs_human approval 120
  sha="$(task_json "$id" | jq -r .patch_sha256)"
  api POST "/api/tasks/$id/approve" '{"patch_sha256":"stale"}'
  expect_eq "approving other changes -> HTTP" "$LAST_CODE" 409
  [ -z "$(branch_of "$id")" ] || die "a branch was pushed although the approval was refused"
  approve "$id"
  expect_eq "the approval step right after approving" "$(step_field "$id" approve .status)" passed
  api POST "/api/tasks/$id/approve" "$(jq -n --arg s "$sha" '{patch_sha256:$s}')"
  expect_eq "approving twice -> HTTP" "$LAST_CODE" 409
  wait_state "$id" completed "" 60
  [ -n "$(branch_of "$id")" ] || die "no branch was pushed"
}

scenario_3() {
  local id answer
  answer="teal-$(openssl rand -hex 4)"
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Ask" "[e2e:s3] Ask what colour")"
  wait_state "$id" needs_human question 120
  expect_eq "the question" "$(task_json "$id" | jq -r .question)" "Which colour should the button be?"
  api_ok POST "/api/tasks/$id/answer" "$(jq -n --arg t "$answer" '{text:$t}')" >/dev/null
  wait_state "$id" needs_human approval 120
  api_ok GET "/api/tasks/$id/diff" | jq -r '.files[] | select(.path=="answer-seen.txt") | .patch' | grep -q "$answer" || die "the agent did not see the answer"
  note "ok: the agent saw the answer and continued"
  cancel_task "$id"
}

scenario_4() {
  local id sid pid_dir hits
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Secret" "[e2e:s4] Print the secret")"
  wait_state "$id" needs_human approval 120
  local log; log="$(step_log "$id" code)"
  printf '%s' "$log" | grep -q 'E2E secret is: \*\*\*' || die "the log does not show the masked value: $(printf '%s' "$log" | head -c 300)"
  printf '%s' "$log" | grep -q "$SECRET_VALUE" && die "the secret value is in the step log"
  note "ok: the log shows ***"
  # the value must be in no file the server or the workers wrote
  hits="$(docker run --rm -v "${PROJECT}_data:/d:ro" "$RUNNER_IMAGE" grep -rl -- "$SECRET_VALUE" /d 2>/dev/null || true)"
  [ -z "$hits" ] || die "the secret is in the server data volume: $hits"
  hits="$(compose exec -T db pg_dump -U farm farm 2>/dev/null | grep -c -- "$SECRET_VALUE" || true)"
  expect_eq "plain-text copies of the secret in the database dump" "$hits" 0
  hits="$(grep -rl --binary-files=text -- "$SECRET_VALUE" "$ROOT/home-a" "$ROOT/home-b" 2>/dev/null | grep -v '/cache/' || true)"
  [ -z "$hits" ] || die "the secret is in worker files: $hits"
  hits="$(compose logs --no-color server 2>&1 | grep -c -- "$SECRET_VALUE" || true)"
  expect_eq "occurrences in the server's own log" "$hits" 0
  note "ok: the value is in no server, database or worker file"
  api_ok GET "/api/projects/$PROJ/secret-log" | jq -e --argjson t "$id" '[.[] | select(.secret_name=="E2E_SECRET" and .task_id==$t and .step_key=="code")] | length >= 1' >/dev/null || die "no secret_log row for task $id"
  note "ok: the audit log has a row for E2E_SECRET"
  cancel_task "$id"
}

scenario_5() {
  local id owner other st
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Retry" "[e2e:s5] Worker dies mid-step")"
  wait_until 120 "attempt 1 to be running" log_has "$id" code "E2E: sleeping (attempt 1)" 1
  owner="$(task_worker "$id")"
  case "$owner" in e2e-a) st=a; other=e2e-b ;; e2e-b) st=b; other=e2e-a ;; *) die "unexpected worker '$owner'" ;; esac
  note "attempt 1 runs on $owner; killing it with SIGKILL"
  kill_node "$st"
  wait_state "$id" needs_human approval 180
  expect_eq "code needed two attempts" "$(step_field "$id" code .attempt)" 2
  expect_eq "attempt 2 ran on the other worker" "$(step_field "$id" code '.runs[] | select(.attempt==2) | .worker.name')" "$other"
  expect_eq "attempt 1 was marked lost" "$(step_field "$id" code '.runs[] | select(.attempt==1) | .status')" lost
  note "restarting $owner: its attempt 1 must be refused as stale"
  start_node "$st"
  wait_until 120 "the revived worker to clean up attempt 1" no_containers "$st"
  expect_eq "attempt 1 stays lost" "$(step_field "$id" code '.runs[] | select(.attempt==1) | .status')" lost
  expect_eq "task is unaffected" "$(task_status "$id")/$(task_reason "$id")" "needs_human/approval"
  # and the server itself answers 409 stale_attempt to a late result of attempt 1
  local sid key code
  sid="$(step_id "$id" code)"
  key="$(cat "$(home_of "$st")/node.key")"
  code="$(curl -sS -o "$ROOT/stale.body" -w '%{http_code}' -X POST -H "Authorization: Bearer $key" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data '{"outcome":"passed","exit_code":0,"duration_s":1,"log_size":0}' "$URL/api/steps/$sid/result?attempt=1")"
  expect_eq "late result of attempt 1 -> HTTP" "$code" 409
  expect_eq "late result error code" "$(jq -r .error "$ROOT/stale.body")" stale_attempt
  cancel_task "$id"
}

scenario_6() {
  local id owner st sid
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s6] Worker restarts mid-step")"
  wait_until 120 "the agent to print tick 3" log_has "$id" code "tick 3" 1
  owner="$(task_worker "$id")"
  case "$owner" in e2e-a) st=a ;; e2e-b) st=b ;; *) die "unexpected worker '$owner'" ;; esac
  note "step runs on $owner; kill -9 and restart right away (lease is $LEASE s)"
  kill_node "$st"
  start_node "$st"
  wait_state "$id" needs_human approval 120
  expect_eq "still attempt 1" "$(step_field "$id" code .attempt)" 1
  expect_eq "run 1 passed" "$(step_field "$id" code '.runs[0].status')" passed
  local ticks; ticks="$(step_log "$id" code 1 | grep '^tick ' | sed 's/^tick //' | tr '\n' ' ')"
  expect_eq "the log has every tick once, in order" "$ticks" "$(seq 1 14 | tr '\n' ' ')"
  cancel_task "$id"
}

scenario_7() {
  local a b w c
  a="$(new_task "$SOLO" "$SOLO_REPO" "E2E Quick" "[e2e:s7a] Small one")"
  b="$(new_task "$SOLO" "$SOLO_REPO" "E2E Quick" "[e2e:s7b] Small two")"
  wait_until 120 "both small tasks to run at the same time" bash -c "[ \"\$(curl -s -b '$JAR' '$URL/api/tasks/$a' | jq -r .status)\" = running ] && [ \"\$(curl -s -b '$JAR' '$URL/api/tasks/$b' | jq -r .status)\" = running ]"
  w="$(new_task "$SOLO" "$SOLO_REPO" "E2E Whole" "[e2e:s7w] Needs the whole worker")"
  c="$(new_task "$SOLO" "$SOLO_REPO" "E2E Quick" "[e2e:s7c] Small, but later than the big one")"
  note "tasks: small #$a #$b, whole-worker #$w, small #$c (created last)"
  for t in $a $b $w $c; do wait_state "$t" needs_human approval 240; done
  local as ae bs be ws we cs
  as="$(step_log "$a" code | sed -n 's/^START //p' | head -1)"; ae="$(step_log "$a" code | sed -n 's/^END //p' | head -1)"
  bs="$(step_log "$b" code | sed -n 's/^START //p' | head -1)"; be="$(step_log "$b" code | sed -n 's/^END //p' | head -1)"
  ws="$(step_log "$w" code | sed -n 's/^START //p' | head -1)"; we="$(step_log "$w" code | sed -n 's/^END //p' | head -1)"
  cs="$(step_log "$c" code | sed -n 's/^START //p' | head -1)"
  note "small #$a $as-$ae, small #$b $bs-$be, whole #$w $ws-$we, small #$c starts $cs"
  [ -n "$as$ae$bs$be$ws$we$cs" ] && [ "$as" -lt "$be" ] && [ "$bs" -lt "$ae" ] || die "the two small tasks did not overlap"
  note "ok: the small tasks overlapped"
  [ "$ws" -ge "$ae" ] && [ "$ws" -ge "$be" ] || die "the whole-worker task started before the small ones finished"
  note "ok: the whole-worker task ran alone"
  [ "$cs" -ge "$we" ] || die "the later small task overtook the whole-worker task"
  note "ok: the later small task did not overtake it"
  for t in $a $b $w $c; do cancel_task "$t"; done
}

scenario_8() {
  local id st sid containers
  api_ok POST "/api/workers/$(worker_id e2e-a)/pause" '{}' >/dev/null
  node_cli b pause >"$ROOT/pause-b.out" 2>&1 || die "farm-node pause failed: $(cat "$ROOT/pause-b.out")"
  note "paused e2e-a from the dashboard API and e2e-b with farm-node pause"
  wait_until 60 "the dashboard to show both workers paused" bash -c "
    [ \"\$(curl -s -b '$JAR' '$URL/api/workers/$(worker_id e2e-a)' | jq -r .status)\" = paused ] &&
    [ \"\$(curl -s -b '$JAR' '$URL/api/workers/$(worker_id e2e-b)' | jq -r .status)\" = paused ]"
  note "dashboard says: e2e-a paused_by=$(worker_json e2e-a | jq -r .paused_by), e2e-b paused_by=$(worker_json e2e-b | jq -r .paused_by)"
  # the dashboard's pause reaches the worker with its next heartbeat (every 10 s)
  wait_until 60 "farm-node status on e2e-a to say it is paused from the dashboard" bash -c "'$ROOT/home-a/.local/bin/farm-node' --home '$(home_of a)' status 2>&1 | grep -qi 'paused from the dashboard'"
  note "ok: farm-node status on e2e-a says: paused from the dashboard, resume it there"
  wait_until 30 "farm-node status on e2e-b to say how to resume" bash -c "'$ROOT/home-b/.local/bin/farm-node' --home '$(home_of b)' status 2>&1 | grep -q 'farm-node resume'"
  note "ok: farm-node status on e2e-b says how to resume"
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s8] Long job, then cancel")"
  local i
  for i in 1 2 3 4 5 6 7 8; do
    sleep 1
    [ "$(task_status "$id")" = queued ] || die "the task left 'queued' while both workers are paused"
  done
  note "ok: no claim in 8 s while both workers were paused (claim interval is 3 s); reason: $(queued_text "$id")"
  node_cli b resume >"$ROOT/resume-b.out" 2>&1 || die "farm-node resume failed: $(cat "$ROOT/resume-b.out")"
  api_ok POST "/api/workers/$(worker_id e2e-a)/resume" '{}' >/dev/null
  wait_until 90 "the task to start" log_has "$id" code "E2E: long job running" 1
  local owner; owner="$(task_worker "$id")"
  case "$owner" in e2e-a) st=a ;; e2e-b) st=b ;; *) die "unexpected worker '$owner'" ;; esac
  [ -n "$(node_containers "$st")" ] || die "no container for the running step on $owner"
  note "running on $owner; cancelling from the dashboard"
  api_ok POST "/api/tasks/$id/cancel" '{}' >/dev/null
  expect_eq "task status" "$(task_status "$id")" canceled
  wait_until 60 "the container to be removed on $owner" no_containers "$st"
  note "ok: the container is gone"
}


scenario_9() {
  local id br
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s9] Investigate, change nothing")"
  wait_state "$id" completed "" 120
  expect_eq "report title" "$(task_json "$id" | jq -r '.report.title // ""')" "Investigation of the e2e repository"
  expect_eq "report source" "$(task_json "$id" | jq -r '.report.source // ""')" file
  expect_eq "no patch" "$(task_json "$id" | jq -r '.patch_sha256 // ""')" ""
  expect_eq "no branch field" "$(task_json "$id" | jq -r '.branch // ""')" ""
  [ -z "$(branch_of "$id")" ] || die "a branch was pushed for a task with no changes"
  expect_eq "the pull request step was skipped" "$(step_field "$id" pr .status)" skipped
  task_json "$id" | jq -e '.actions | index("send_back") != null' >/dev/null || die "send_back is not offered on a completed task without changes"
  note "ok: completed with a report, no branch, send back offered"
  api_ok POST "/api/tasks/$id/send-back" '{"text":"Please add a file after all."}' >/dev/null
  wait_state "$id" needs_human approval 120
  api_ok GET "/api/tasks/$id/diff" | jq -e '[.files[].path] | index("s9.txt") != null' >/dev/null || die "the reopened task has no s9.txt"
  note "ok: send back reopened it and the agent changed a file"
  cancel_task "$id"
}

scenario_10() {
  local id other
  id="$(new_task "$SOLOB" "$SOLOB_REPO" "E2E Plan" "[e2e:s10] Plan with two questions")"
  wait_state "$id" needs_human question 120
  expect_eq "question cards" "$(task_json "$id" | jq -r '.questions | length')" 2
  expect_eq "first title" "$(task_json "$id" | jq -r '.questions[0].title')" "Which colour should the button be?"
  expect_eq "recommended option" "$(task_json "$id" | jq -r '.questions[0].recommended')" 0
  # a single answers entry is refused; empty answers too
  api POST "/api/tasks/$id/answer" '{"answers":["blue"]}'
  expect_eq "one answer for two questions -> HTTP" "$LAST_CODE" 400
  # the worker has one slot and it is free while the question is open
  expect_eq "worker e2e-b has one slot" "$(worker_json e2e-b | jq -r .slots_total)" 1
  other="$(new_task "$SOLOB" "$SOLOB_REPO" "E2E Quick" "[e2e:s2] Another task while a question is open")"
  wait_state "$other" needs_human approval 120
  expect_eq "the question is still open" "$(task_status "$id")/$(task_reason "$id")" "needs_human/question"
  note "ok: the one-slot worker ran another task while the question waited"
  cancel_task "$other"
  api_ok POST "/api/tasks/$id/answer" '{"answers":["blue","square"]}' >/dev/null
  wait_state "$id" needs_human approval 180
  expect_eq "plan text kept" "$(task_json "$id" | jq -r '.plan.title // ""')" "E2E plan"
  local seen; seen="$(api_ok GET "/api/tasks/$id/diff" | jq -r '.files[] | select(.path=="prompt-seen.txt") | .patch')"
  printf '%s' "$seen" | grep -q '+plan-token: [1-9]' || die "the Code prompt lacks the plan: $seen"
  printf '%s' "$seen" | grep -q '+answer-blue: [1-9]' || die "the Code prompt lacks the first answer: $seen"
  printf '%s' "$seen" | grep -q '+answer-square: [1-9]' || die "the Code prompt lacks the second answer: $seen"
  note "ok: the plan and both answers reached the Code prompt"
  cancel_task "$id"
}

scenario_11() {
  local id a1 a2 s
  id="$(new_task "$S11" "$S11_REPO" "E2E Multi" "[e2e:s11] Setup script and multi-line check")"
  wait_state "$id" needs_human approval 240
  expect_eq "check rounds used" "$(step_field "$id" test .loops_used)" 1
  s="$(step_log "$id" code 1)"
  printf '%s' "$s" | grep -q 'setup secret is \*\*\*' || die "setup output does not show the masked secret: $(printf '%s' "$s" | head -c 400)"
  printf '%s' "$s" | grep -q 'setup marker: ready' || die "the setup script did not run before the agent"
  printf '%s' "$s" | grep -q "$SECRET_VALUE" && die "the secret is in the agent log"
  note "ok: multi-line setup ran, its secret is masked"
  a1="$(step_log "$id" test 1)"; a2="$(step_log "$id" test 2)"
  printf '%s' "$a1" | grep -q 'check line 1' || die "check attempt 1 did not start: $a1"
  printf '%s' "$a1" | grep -q 'check line 3' && die "a failing middle line did not stop the check"
  printf '%s' "$a2" | grep -q 'check line 3' || die "check attempt 2 did not pass: $a2"
  printf '%s' "$a1$a2" | grep -q 'check secret is \*\*\*' || die "the check log does not show the masked secret"
  printf '%s' "$a1$a2" | grep -q "$SECRET_VALUE" && die "the secret is in a check log"
  note "ok: the failing middle line failed the check; the fixed run passed; secret masked"
  api_ok GET "/api/projects/$S11/secret-log" | jq -e --argjson t "$id" '([.[] | select(.secret_name=="E2E_SECRET" and .task_id==$t) | .step_key] | unique) as $k | ($k | index("code") != null) and ($k | index("test") != null)' >/dev/null || die "the audit list lacks code and test rows for task $id"
  note "ok: audited for the agent step and the check step"
  cancel_task "$id"
}

scenario_12() {
  local a b pid_before as ae bs be
  pid_before="$(cat "$(pid_file b)")"
  expect_eq "e2e-b starts with one slot" "$(worker_json e2e-b | jq -r .slots_total)" 1
  a="$(new_task "$SOLOB" "$SOLOB_REPO" "E2E Quick" "[e2e:s12a] Slow one")"
  wait_until 120 "the first task to run" log_has "$a" code "START" 1
  b="$(new_task "$SOLOB" "$SOLOB_REPO" "E2E Quick" "[e2e:s12b] Slow two")"
  sleep 5
  expect_eq "the second task waits on one slot" "$(task_status "$b")" queued
  api_ok PATCH "/api/workers/$(worker_id e2e-b)" '{"slots":2}' >/dev/null
  expect_eq "slots after the change" "$(worker_json e2e-b | jq -r .slots_total)" 2
  wait_until 60 "the second task to start while the first still runs" log_has "$b" code "START" 1
  for t in $a $b; do wait_state "$t" needs_human approval 240; done
  as="$(step_log "$a" code | sed -n 's/^START //p' | head -1)"; ae="$(step_log "$a" code | sed -n 's/^END //p' | head -1)"
  bs="$(step_log "$b" code | sed -n 's/^START //p' | head -1)"; be="$(step_log "$b" code | sed -n 's/^END //p' | head -1)"
  note "first $as-$ae, second $bs-$be"
  [ -n "$as$ae$bs$be" ] && [ "$bs" -lt "$ae" ] || die "the two tasks did not overlap after raising the slots"
  expect_eq "the worker process was not restarted" "$(cat "$(pid_file b)")" "$pid_before"
  kill -0 "$pid_before" 2>/dev/null || die "worker e2e-b is not running"
  note "ok: two tasks overlapped on e2e-b without a restart"
  for t in $a $b; do cancel_task "$t"; done
  api_ok PATCH "/api/workers/$(worker_id e2e-b)" '{"slots":1}' >/dev/null
  api PATCH "/api/workers/$(worker_id e2e-b)" '{"slots":0}'
  expect_eq "slots 0 refused -> HTTP" "$LAST_CODE" 400
}

scenario_13() {
  local id s owner st sid key code aid dl hdr other
  api_ok PUT "/api/projects/$PROJ/skills/e2e-skill" '{"body":"---\ndescription: E2E skill\n---\nAlways say hello.\n"}' >/dev/null
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Model" "[e2e:s13] Model, skill and a screenshot")"
  wait_until 120 "the agent to open the upload window" log_has "$id" code "E2E: s13 window open" 1
  s="$(step_log "$id" code 1)"
  printf '%s' "$s" | grep -q 'ASSIGN model=e2e-model-1' || die "model did not arrive: $(printf '%s' "$s" | head -c 300)"
  printf '%s' "$s" | grep -q 'ASSIGN effort=high' || die "effort did not arrive"
  printf '%s' "$s" | grep -q 'ASSIGN skill_name=e2e-skill' || die "the skill is not in the assignment"
  printf '%s' "$s" | grep -q 'SKILL FILE: .*E2E skill' || die "the skill file is not in /farm/in/skills"
  printf '%s' "$s" | grep -q 'PROMPT names the skill file' || die "the prompt does not name the skill file"
  printf '%s' "$s" | grep -q 'ASSIGN subagents_empty=1' || die "a script profile must get no subagents"
  note "ok: model, effort, skill reached the agent (subagents are for Claude profiles only and are covered by Go tests)"
  # the server refuses a fake PNG sent by hand while the worker holds the attempt
  owner="$(task_worker "$id")"
  case "$owner" in e2e-a) st=a ;; e2e-b) st=b ;; *) die "unexpected worker '$owner'" ;; esac
  sid="$(step_id "$id" code)"; key="$(cat "$(home_of "$st")/node.key")"
  code="$(curl -sS -o "$ROOT/art.body" -w '%{http_code}' -X PUT -H "Authorization: Bearer $key" -H 'X-Farm-Protocol: 1' --data-binary 'not an image' "$URL/api/steps/$sid/artifacts/hand.png?attempt=1")"
  case "$code" in 4*) note "ok: a fake hand.png is refused (HTTP $code)" ;; *) die "a fake PNG was accepted: HTTP $code" ;; esac
  wait_state "$id" needs_human approval 120
  expect_eq "artifacts listed" "$(task_json "$id" | jq -r '[.artifacts[].name] | sort | join(",")')" "good.png"
  expect_eq "artifact type" "$(task_json "$id" | jq -r '.artifacts[0].content_type')" image/png
  step_log "$id" code | grep -q 'fake.png' || die "the log does not say fake.png was skipped"
  aid="$(task_json "$id" | jq -r '.artifacts[0].id')"
  hdr="$ROOT/art.hdr"; dl="$ROOT/art.png"
  curl -sS -D "$hdr" -o "$dl" -b "$JAR" -H "Origin: $URL" "$URL/api/tasks/$id/artifacts/$aid"
  grep -qi '^content-type: image/png' "$hdr" || die "download Content-Type: $(cat "$hdr")"
  grep -qi '^x-content-type-options: nosniff' "$hdr" || die "download lacks nosniff"
  [ "$(head -c 4 "$dl" | od -An -tx1 | tr -d ' \n')" = "89504e47" ] || die "the downloaded file is not the PNG"
  note "ok: good.png uploaded and downloaded; fake.png was skipped by the worker"
  # another task's artifact id is not served under this task
  other="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s2] other")"
  api GET "/api/tasks/$other/artifacts/$aid"
  expect_eq "artifact of another task -> HTTP" "$LAST_CODE" 404
  cancel_task "$other"
  cancel_task "$id"
}

scenario_14() {
  local tok reg wid key code
  tok="$(api_ok POST /api/worker-tokens | jq -r .token)"
  reg="$(curl -sS -X POST -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data "$(jq -n --arg t "$tok" '{token:$t,name:"e2e-old",os:"linux",arch:"amd64",node_version:"0.0.1"}')" "$URL/api/node/register")"
  wid="$(printf '%s' "$reg" | jq -r .worker_id)"; key="$(printf '%s' "$reg" | jq -r .node_key)"
  [ -n "$wid" ] && [ "$wid" != null ] || die "register failed: $reg"
  expect_eq "no update notice between register and hello" "$(api_ok GET "/api/workers/$wid" | jq -r .update_required)" false
  # a hello without revision, as an old farm-node sends it
  code="$(curl -sS -o "$ROOT/hello.body" -w '%{http_code}' -X POST -H "Authorization: Bearer $key" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data '{"os":"linux","arch":"amd64","node_version":"0.0.1","cores":4,"ram_total_mb":8000,"slots":2,"capabilities":["docker"],"profiles":[{"name":"demo","harness":"script","model":"","version":"1","auth":"none","status":"ready","available_in_s":null,"max_concurrent":2}]}' "$URL/api/node/hello")"
  expect_eq "hello -> HTTP" "$code" 200
  expect_eq "update_required" "$(api_ok GET "/api/workers/$wid" | jq -r .update_required)" true
  api_ok GET "/api/workers/$wid" | jq -e '.update_command | test("install.sh")' >/dev/null || die "no update command: $(cat "$LAST")"
  expect_eq "worker status" "$(api_ok GET "/api/workers/$wid" | jq -r .status)" needs_attention
  # it is eligible for nothing: a pinned task gets no claim
  local t cl body
  body="$(jq -n --argjson p "$PROJ" --argjson r "$REPO_ID" --argjson w "$wid" '{project_id:$p, repository_id:$r, pipeline_name:"E2E Quick", description:"[e2e:s2] pinned to the old worker", done_when:"x", worker_id:$w}')"
  t="$(api_ok POST /api/tasks "$body" | jq -r .id)"
  cl="$(curl -sS -X POST -H "Authorization: Bearer $key" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "claim gives no assignment" "$(printf '%s' "$cl" | jq -r '.assignment')" null
  code="$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $key" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{"steps":[],"problems":[]}' "$URL/api/node/heartbeat")"
  expect_eq "heartbeat -> HTTP" "$code" 200
  note "task: $(queued_text "$t")"
  cancel_task "$t"
  api_ok DELETE "/api/workers/$wid" >/dev/null
}

scenario_15() {
  local id id2 good bad body
  id="$(new_task "$S15" "$S15_REPO" "E2E Secret" "[e2e:s15] Suggest two facts")"
  wait_state "$id" needs_human approval 120
  expect_eq "two suggested facts" "$(task_json "$id" | jq -r '[.proposals[] | select(.kind=="fact" and .status=="proposed")] | length')" 2
  task_json "$id" | grep -q -- "$SECRET_VALUE" && die "the secret is in the task detail, suggestions included"
  task_json "$id" | jq -e '[.proposals[].body] | any(contains("***"))' >/dev/null || die "the fact that held the secret does not show ***: $(task_json "$id" | jq -c '[.proposals[].body]')"
  note "ok: the secret in a suggested fact is ***"
  good="$(task_json "$id" | jq -r '.proposals[] | select(.body | test("make migrate")) | .id')"
  bad="$(task_json "$id" | jq -r '.proposals[] | select(.body | test("expires monthly")) | .id')"
  [ -n "$good" ] && [ -n "$bad" ] || die "the suggestions are not the ones the agent wrote: $(task_json "$id" | jq -c '[.proposals[].body]')"
  api_ok POST "/api/proposals/$good/approve" '{}' >/dev/null
  api_ok POST "/api/proposals/$bad/reject" '{}' >/dev/null
  api POST "/api/proposals/$good/approve" '{}'
  expect_eq "approving twice -> HTTP" "$LAST_CODE" 409
  expect_eq "facts in the project memory" "$(api_ok GET "/api/projects/$S15/memory" | jq -r '.facts | length')" 1
  api_ok GET "/api/projects/$S15/memory" | jq -e '.facts[0].body | test("make migrate")' >/dev/null || die "the approved fact is not in the memory"
  expect_eq "the fact names its task" "$(api_ok GET "/api/projects/$S15/memory" | jq -r '.facts[0].task.id')" "$id"
  approve "$id"
  wait_state "$id" completed "" 60
  expect_eq "the summary of task 1 exists" "$(api_ok GET "/api/projects/$S15/memory" | jq -r --argjson t "$id" '[.summaries[] | select(.task.id==$t)] | length')" 1
  expect_eq "the summary is for prompts (a person approved the work)" "$(api_ok GET "/api/projects/$S15/memory" | jq -r --argjson t "$id" '.summaries[] | select(.task.id==$t) | .in_prompts')" true
  id2="$(new_task "$S15" "$S15_REPO" "E2E Quick" "[e2e:s15b] Suggest two facts again, look at the prompt")"
  wait_state "$id2" needs_human approval 120
  body="$(api_ok GET "/api/tasks/$id2/diff" | jq -r '.files[] | select(.path=="s15b-seen.txt") | .patch')"
  printf '%s' "$body" | grep -q '+has-approved: [1-9]' || die "the second prompt lacks the approved fact: $body"
  printf '%s' "$body" | grep -q '+has-rejected: 0' || die "the second prompt has the rejected fact: $body"
  printf '%s' "$body" | grep -q '+has-summary: [1-9]' || die "the second prompt lacks the summary of task 1: $body"
  note "ok: the next prompt has the approved fact and the summary, not the rejected fact"
  cancel_task "$id2"
}

scenario_16() {
  local out id sk ag ids
  out="$(api_ok POST "/api/projects/$S16/actions/setup" "$(jq -n --argjson r "$S16_REPO" '{repository_id:$r, profile:"demo", notes:"[e2e:s16] Look at the repository"}')")"
  id="$(printf '%s' "$out" | jq -r .id)"
  expect_eq "the task is a function" "$(task_json "$id" | jq -r .action)" setup
  api POST "/api/projects/$S16/actions/setup" '{"profile":"demo"}'
  expect_eq "starting it again while it runs -> HTTP" "$LAST_CODE" 409
  wait_state "$id" completed "" 180
  step_log "$id" study | grep -q 'workspace write refused' || die "the agent could write to the workspace: $(step_log "$id" study | head -c 400)"
  note "ok: a write to the workspace failed"
  step_log "$id" study | grep -q 'Sent 2 suggestions for the project memory' || die "the worker did not send 2 suggestions: $(step_log "$id" study | tail -n 12)"
  expect_eq "open suggestions" "$(task_json "$id" | jq -r '[.proposals[] | select(.status=="proposed")] | length')" 2
  expect_eq "paths of the suggestions" "$(task_json "$id" | jq -r '[.proposals[].path] | sort | join(",")')" ".claude/agents/db-expert.md,.claude/skills/deploy/SKILL.md"
  note "ok: the link AGENTS.md was refused, the skill and the helper were taken"
  [ -z "$(git --git-dir="$REMOTE16" for-each-ref --format='%(refname:short)' 'refs/heads/farm/')" ] || die "a branch was pushed"
  expect_eq "main of the repository" "$(git --git-dir="$REMOTE16" rev-parse refs/heads/main)" "$MAIN16_SHA"
  expect_eq "no patch" "$(task_json "$id" | jq -r '.patch_sha256 // ""')" ""
  sk="$(task_json "$id" | jq -r '.proposals[] | select(.kind=="skill") | .id')"
  ag="$(task_json "$id" | jq -r '.proposals[] | select(.kind=="agent") | .id')"
  api POST "/api/projects/$S16/proposals/import" "$(jq -n --argjson i "$ag" '{ids:[$i]}')"
  expect_eq "importing a helper through the import route -> HTTP" "$LAST_CODE" 400
  api_ok POST "/api/projects/$S16/proposals/import" "$(jq -n --argjson i "$sk" '{ids:[$i]}')" >/dev/null
  api_ok POST "/api/proposals/$ag/approve" '{}' >/dev/null
  expect_eq "the skill is in the project" "$(api_ok GET "/api/projects/$S16" | jq -r '.skills[] | select(.name=="deploy") | .source_path')" ".claude/skills/deploy/SKILL.md"
  expect_eq "the helper is in the project" "$(api_ok GET "/api/projects/$S16/agents" | jq -r '.[] | select(.name=="db-expert") | .source')" project
  expect_eq "the repository's own copy of the rules" "$(api_ok GET "/api/projects/$S16/memory" | jq -r '.files | length')" 0
}

scenario_17() {
  local id a1 a2 a3
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Test" "[e2e:s17] Script, then tester")"
  wait_state "$id" needs_human approval 300
  expect_eq "rounds used (script failed once, tester asked once)" "$(step_field "$id" look .loops_used)" 2
  expect_eq "Code ran three times" "$(step_field "$id" code .attempt)" 3
  expect_eq "the runs of the test" "$(step_field "$id" look '[.runs[].status] | join(",")')" "rejected,rejected,passed"
  a1="$(step_log "$id" look 1)"; a2="$(step_log "$id" look 2)"; a3="$(step_log "$id" look 3)"
  printf '%s' "$a1" | grep -q 'feature.txt is not fixed yet' || die "the script of attempt 1 did not run: $a1"
  printf '%s' "$a1" | grep -q 'The script exited with code 3' || printf '%s' "$a1" | grep -q 'failed with exit code 3' || die "attempt 1 does not say the script failed: $a1"
  printf '%s' "$a1" | grep -q 'E2E agent:' && die "the agent started although the script failed"
  note "ok: the script failed, the agent did not start"
  printf '%s' "$a2" | grep -q 'site started' || die "the script of attempt 2 did not start the site: $a2"
  printf '%s' "$a2" | grep -q 'E2E tester: the site answered: hello from the e2e site' || die "the tester did not reach the server the script started: $a2"
  note "ok: the tester reached the server that the script left running"
  printf '%s' "$a3" | grep -q 'E2E tester wrote a verdict' || die "attempt 3 has no tester: $a3"
  api_ok GET "/api/tasks/$id/diff" | jq -e '[.files[].path] | index("notes.txt") != null' >/dev/null || die "the remarks did not reach Code: no notes.txt"
  note "ok: the tester's remarks went back to Code"
  task_json "$id" | jq -e '[.artifacts[] | select(.step_key=="look" and .name=="site.png")] | length >= 1' >/dev/null || die "no screenshot of the test: $(task_json "$id" | jq -c '.artifacts')"
  expect_eq "found_problems after an ok run" "$(step_field "$id" look .found_problems)" false
  note "ok: the screenshot is on the task page"
  cancel_task "$id"
}

scenario_18() {
  local id
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Look" "[e2e:s18] Only report")"
  wait_state "$id" needs_human approval 240
  expect_eq "the step passed" "$(step_field "$id" look .status)" passed
  expect_eq "the step only reports" "$(step_field "$id" look .blocking)" false
  expect_eq "but its run found problems" "$(step_field "$id" look '.runs[-1].status')" rejected
  expect_eq "found_problems" "$(step_field "$id" look .found_problems)" true
  task_json "$id" | jq -r .subtitle | grep -q 'Look at the site found problems' || die "the approval text does not name the problem: $(task_json "$id" | jq -r .subtitle)"
  note "ok: $(task_json "$id" | jq -r .subtitle)"
  expect_eq "Code ran once" "$(step_field "$id" code .attempt)" 1
  step_log "$id" look 1 | grep -q 'E2E tester: the site answered: hello from the e2e site' || die "the tester did not reach the site: $(step_log "$id" look 1)"
  note "ok: the tester ran and saw the page the script started"
  cancel_task "$id"
}

scenario_19() {
  local id body
  api_ok PUT /api/agents/coder "$(jq -n '{title:"Coder", description:"The author of the change.", model:"", effort:"", tools:[], instructions:"E2E-CODER-TEXT: write the file and say nothing else."}')" >/dev/null
  api_ok PUT "/api/projects/$PROJ/skills/offer-skill" '{"body":"---\ndescription: An offered skill\n---\nSay hi.\n","offer":true}' >/dev/null
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s19] Changed Coder text")"
  wait_state "$id" needs_human approval 120
  body="$(api_ok GET "/api/tasks/$id/diff" | jq -r '.files[] | select(.path=="s19-seen.txt") | .patch')"
  printf '%s' "$body" | grep -q '+custom-coder: [1-9]' || die "the changed Coder text is not in the prompt: $body"
  printf '%s' "$body" | grep -q '+builtin-coder: 0' || die "the built-in Coder text is still in the prompt: $body"
  printf '%s' "$body" | grep -q '+offered-skill: [1-9]' || die "the offered skill is not in the prompt: $body"
  note "ok: the changed text and the offered skill are in the prompt"
  cancel_task "$id"
  api_ok DELETE /api/agents/coder >/dev/null
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s19] After the reset")"
  wait_state "$id" needs_human approval 120
  body="$(api_ok GET "/api/tasks/$id/diff" | jq -r '.files[] | select(.path=="s19-seen.txt") | .patch')"
  printf '%s' "$body" | grep -q '+custom-coder: 0' || die "the changed text survived the reset: $body"
  printf '%s' "$body" | grep -q '+builtin-coder: [1-9]' || die "the built-in text did not come back: $body"
  note "ok: after the reset the built-in text is back"
  cancel_task "$id"
  api_ok DELETE "/api/projects/$PROJ/skills/offer-skill" >/dev/null
}

scenario_20() {
  local old new val spec out id
  old='# E2E edit: this comment is above everything
name: E2E Edit
on_node_lost: ask
steps:
  # the author
  - {id: code, type: agent, profile: demo}   # stays as it is
  - id: test
    type: check
    # what the check does
    run: |
      echo "check says old"
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
  val="$(api_ok POST /api/pipelines/validate "$(jq -n --arg y "$old" '{yaml:$y}')")"
  [ "$(printf '%s' "$val" | jq -r .ok)" = true ] || die "the commented pipeline is not valid: $val"
  expect_eq "ranges: one per step" "$(printf '%s' "$val" | jq -r '[.ranges[].id] | join(",")')" "code,test,approve,pr"
  spec="$(printf '%s' "$val" | jq -c '.spec | (.steps[] | select(.id=="test") | .run) |= "echo \"check says new\"\n"')"
  out="$(api_ok POST /api/pipelines/edit "$(jq -n --arg y "$old" --argjson s "$spec" '{yaml:$y, spec:$s}')")"
  [ "$(printf '%s' "$out" | jq -r .ok)" = true ] || die "edit refused: $out"
  new="$(printf '%s' "$out" | jq -r .yaml)"
  expect_eq "changed lines" "$(diff <(printf '%s\n' "${old%$'\n'}") <(printf '%s\n' "$new") | grep -c '^[<>]')" 2
  printf '%s' "$new" | grep -q '# stays as it is' || die "a comment was lost: $new"
  printf '%s' "$new" | grep -q '# what the check does' || die "a comment inside the step was lost: $new"
  printf '%s' "$new" | grep -q '# the author' || die "a comment above a step was lost: $new"
  printf '%s' "$new" | grep -q 'check says new' || die "the step was not changed: $new"
  note "ok: one step changed, the other lines and the comments are the same"
  api_ok POST /api/pipelines "$(jq -n --arg y "$new" '{yaml:$y}')" >/dev/null
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Edit" "[e2e:s20] Run the edited pipeline")"
  wait_state "$id" needs_human approval 120
  log_has "$id" test 'check says new' 1 || die "the edited check did not run: $(step_log "$id" test 1)"
  note "ok: a task ran from the edited pipeline"
  cancel_task "$id"
}

scenario_21() {
  local tok reg wid key code cl t body
  tok="$(api_ok POST /api/worker-tokens | jq -r .token)"
  reg="$(curl -sS -X POST -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data "$(jq -n --arg t "$tok" '{token:$t,name:"e2e-r2",os:"linux",arch:"amd64",node_version:"0.0.2"}')" "$URL/api/node/register")"
  wid="$(printf '%s' "$reg" | jq -r .worker_id)"; key="$(printf '%s' "$reg" | jq -r .node_key)"
  [ -n "$wid" ] && [ "$wid" != null ] || die "register failed: $reg"
  code="$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $key" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data '{"os":"linux","arch":"amd64","node_version":"0.0.2","revision":2,"cores":4,"ram_total_mb":8000,"slots":2,"capabilities":["docker","local_repos"],"profiles":[{"name":"demo","harness":"script","model":"","version":"1","auth":"none","status":"ready","available_in_s":null,"max_concurrent":2}]}' "$URL/api/node/hello")"
  expect_eq "hello -> HTTP" "$code" 200
  expect_eq "revision 2 is not update_required" "$(api_ok GET "/api/workers/$wid" | jq -r .update_required)" false
  expect_eq "revision 2 is outdated" "$(api_ok GET "/api/workers/$wid" | jq -r .outdated)" true
  api_ok GET "/api/workers/$wid" | jq -e '.update_command | test("install.sh")' >/dev/null || die "no update command: $(cat "$LAST")"
  [ "$(api_ok GET "/api/workers/$wid" | jq -r .status)" != needs_attention ] || die "an outdated worker must not need attention"
  body="$(jq -n --argjson p "$PROJ" --argjson r "$REPO_ID" --argjson w "$wid" '{project_id:$p, repository_id:$r, pipeline_name:"E2E Quick", description:"[e2e:s2] pinned to the revision 2 worker", done_when:"x", worker_id:$w}')"
  t="$(api_ok POST /api/tasks "$body" | jq -r .id)"
  cl="$(curl -sS -X POST -H "Authorization: Bearer $key" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "it gets the Code step" "$(printf '%s' "$cl" | jq -r '.assignment.step.type')" agent
  expect_eq "the assignment asks for facts (the project default)" "$(printf '%s' "$cl" | jq -r '.assignment.proposals // ""')" facts
  cancel_task "$t"
  api_ok DELETE "/api/workers/$wid" >/dev/null
}

# seen TASK FILE: what the scripted agent wrote about its prompt (the added lines of the file in the diff)
seen() { api_ok GET "/api/tasks/$1/diff" | jq -r --arg f "$2" '.files[] | select(.path==$f) | .patch' | sed -n 's/^+\([^+]\)/\1/p'; }
# waits_at TASK STEP: the task waits for the approval STEP
waits_at() {
  local j; j="$(task_json "$1")" || return 1
  printf '%s' "$j" | jq -e --arg k "$2" '(.steps | map(.key) | index($k)) as $i | .status=="needs_human" and .human_reason=="approval" and (.steps[:$i] | all(.status=="passed")) and .steps[$i].status!="passed"' >/dev/null
}
# hand_register NAME REVISION: a worker played by this script; sets HAND_ID and HAND_KEY
hand_register() {
  local tok reg code
  tok="$(api_ok POST /api/worker-tokens | jq -r .token)"
  reg="$(curl -sS -X POST -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data "$(jq -n --arg t "$tok" --arg n "$1" '{token:$t,name:$n,os:"linux",arch:"amd64",node_version:"0.0.3"}')" "$URL/api/node/register")"
  HAND_ID="$(printf '%s' "$reg" | jq -r .worker_id)"; HAND_KEY="$(printf '%s' "$reg" | jq -r .node_key)"
  [ -n "$HAND_ID" ] && [ "$HAND_ID" != null ] || die "register failed: $reg"
  code="$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $HAND_KEY" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data "$(jq -n --argjson r "$2" '{os:"linux",arch:"amd64",node_version:"0.0.3",revision:$r,cores:4,ram_total_mb:8000,slots:2,capabilities:["docker","local_repos"],profiles:[{name:"demo",harness:"script",model:"",version:"1",auth:"none",status:"ready",available_in_s:null,max_concurrent:2}]}')" "$URL/api/node/hello")"
  [ "$code" = 200 ] || die "hello of $1 answered $code"
}
hand_beat() { # KEY JSON-EXTRA: a heartbeat of a worker played by hand; prints the answer
  curl -sS -X POST -H "Authorization: Bearer $1" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data "$(jq -n --argjson x "$2" '{state:"ready",uptime_s:1,ram_free_mb:4000,disk_free_mb:50000,steps:[],problems:[]} + $x')" "$URL/api/node/heartbeat"
}
pinned_task() { # PIPELINE "description" WORKER_ID -> task id
  api_ok POST /api/tasks "$(jq -n --argjson p "$PROJ" --argjson r "$REPO_ID" --arg pl "$1" --arg d "$2" --argjson w "$3" \
    '{project_id:$p, repository_id:$r, pipeline_name:$pl, description:$d, done_when:"x", worker_id:$w}')" | jq -r .id
}

scenario_22() {
  local id
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Research" "[e2e:s22] What is in this repository?")"
  wait_state "$id" completed "" 120
  log_has "$id" research "workspace write refused" 1 || die "the Analyst could write to the workspace: $(step_log "$id" research 1 | head -c 400)"
  note "ok: a write to the workspace failed"
  log_has "$id" research "the prompt has the text of the Analyst" 1 || die "the step did not run as the Analyst"
  expect_eq "the step" "$(step_field "$id" research '.component + ", " + .files')" "Analyst, read"
  expect_eq "stage" "$(task_json "$id" | jq -r .stage_label)" "Report ready"
  expect_eq "subtitle" "$(task_json "$id" | jq -r .subtitle)" "Report ready, no code changes"
  expect_eq "the report" "$(task_json "$id" | jq -r .report.title)" "The first answer"
  expect_eq "no branch" "$(task_json "$id" | jq -r '.branch // ""')$(branch_of "$id")" ""
  api GET "/api/tasks/$id/patch"
  expect_eq "download of a patch that does not exist -> HTTP" "$LAST_CODE" 404
  expect_eq "the summary is not for prompts (nobody approved it)" "$(api_ok GET "/api/projects/$PROJ/memory" | jq -r --argjson t "$id" '.summaries[] | select(.task.id==$t) | .in_prompts')" false
  api_ok POST "/api/tasks/$id/send-back" '{"text":"e2e-more-detail: name the line."}' >/dev/null
  wait_until 120 "the second answer" bash -c "curl -s -b '$JAR' '$URL/api/tasks/$id' | jq -e '.status==\"completed\" and .report.title==\"The second answer\"'"
  log_has "$id" research "the note is in the prompt" 2 || die "the note did not reach the second run"
  expect_eq "research ran twice" "$(step_field "$id" research .attempt)" 2
}

scenario_23() {
  local proj pid rid md conv input id pipe ver body
  proj="$(api_ok POST /api/projects "$(proj_body e2e-components '[]')")"
  pid="$(printf '%s' "$proj" | jq -r .id)"; rid="$(printf '%s' "$proj" | jq -r '.repositories[0].id')"
  api_ok POST "/api/projects/$pid/facts" '{"body":"e2e-memory-fact: the button is teal."}' >/dev/null
  md='---
name: coder-2
description: Writes the change with the tests first.
farm:
  title: Coder 2.0
  component: agent
  receives: [rules, plan, reports]
---

E2E-OWN-CODER: write the failing test first.
'
  conv="$(api_ok POST /api/agents/convert "$(jq -n --arg m "$md" '{name:"", project_id:0, md:$m}')")"
  [ "$(printf '%s' "$conv" | jq -r .ok)" = true ] || die "the file was refused: $conv"
  expect_eq "the farm fills in what the file leaves out" "$(printf '%s' "$conv" | jq -r '.input | [.model, .effort, .codex_model, .files, .asks] | join(" ")')" "claude-sonnet-5-6 medium gpt-6.2-sol keep never"
  input="$(printf '%s' "$conv" | jq -c .input)"
  expect_eq "the saved component has the same file" "$(api_ok PUT /api/agents/coder-2 "$input" | jq -r .md)" "$(printf '%s' "$conv" | jq -r .md)"
  pipe="$(api_ok POST /api/pipelines "$(jq -n --arg y 'name: E2E Own
on_node_lost: ask
steps:
  - {id: code, type: agent, component: coder-2, profile: demo}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
' '{yaml:$y}')")"

  id="$(new_task "$pid" "$rid" "E2E Quick" "[e2e:s23a] The built-in Coder")"
  wait_state "$id" needs_human approval 120
  body="$(seen "$id" s23-seen.txt)"
  printf '%s' "$body" | grep -q 'has-fact: [1-9]' || die "the built-in Coder does not get the fact, so this proves nothing: $body"
  cancel_task "$id"
  id="$(new_task "$pid" "$rid" "E2E Own" "[e2e:s23b] My own Coder")"
  wait_state "$id" needs_human approval 120
  body="$(seen "$id" s23-seen.txt)"
  printf '%s' "$body" | grep -q 'own-text: [1-9]' || die "the text of Coder 2.0 is not in the prompt: $body"
  printf '%s' "$body" | grep -q 'builtin-coder: 0' || die "the built-in text is in the prompt too: $body"
  printf '%s' "$body" | grep -q 'has-fact: 0' || die "the memory is in the prompt although it is switched off: $body"
  expect_eq "the step names its component" "$(step_field "$id" code .component)" "Coder 2.0"
  note "ok: its text is in the prompt, the memory is not"
  cancel_task "$id"

  api DELETE /api/agents/coder-2
  expect_eq "deleting it while a pipeline uses it -> HTTP" "$LAST_CODE $(jq -r .error "$LAST")" "409 in_use"
  grep -q 'E2E Own' "$LAST" || die "the answer does not name the pipeline: $(cat "$LAST")"
  api_ok PUT "/api/projects/$pid/agents/coder-2" "$(printf '%s' "$input" | jq -c '.instructions="E2E: only here."')" >/dev/null
  api_ok PUT "/api/projects/$pid/agents/coder-2/enabled" '{"enabled":false}' >/dev/null
  expect_eq "the farm knows which project has a version" "$(api_ok GET /api/agents | jq -r '.[] | select(.name=="coder-2") | .changed_in | join(",")')" e2e-components
  api POST /api/tasks "$(jq -n --argjson p "$pid" --argjson r "$rid" '{project_id:$p, repository_id:$r, pipeline_name:"E2E Own", description:"[e2e:s23c] refused", done_when:"x"}')"
  expect_eq "a task with a component that is switched off -> HTTP" "$LAST_CODE" 400
  jq -r '.fields["steps.code.component"]' "$LAST" | grep -q 'Coder 2.0 is switched off in this project' || die "the answer does not name it: $(cat "$LAST")"
  note "ok: $(jq -r '.fields["steps.code.component"]' "$LAST")"

  ver="$(printf '%s' "$pipe" | jq -r .version)"
  api_ok PUT "/api/pipelines/$(printf '%s' "$pipe" | jq -r .id)" "$(printf '%s' "$pipe" | jq -c --argjson v "$ver" '{yaml:(.yaml | sub("component: coder-2, "; "")), version:$v}')" >/dev/null
  api DELETE /api/agents/coder-2
  expect_eq "deleting it after the pipeline let go of it -> HTTP" "$LAST_CODE" 204
  expect_eq "versions left in the project" "$(api_ok GET "/api/projects/$pid/agents" | jq -r '[.[] | select(.name=="coder-2")] | length')" 0
}

scenario_24() {
  local id sha dir warn
  warn="$(api_ok POST /api/pipelines/validate "$(jq -n --arg y 'name: x
steps:
  - {id: code, type: agent, profile: demo}
  - {id: pr, type: pull_request}
' '{yaml:$y}')")"
  expect_eq "the validator allows it and warns" "$(printf '%s' "$warn" | jq -r '"\(.ok) \([.warnings[].code] | join(","))"')" "true push_without_approval"
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Push" "[e2e:s24a] Push without asking")"
  wait_state "$id" completed "" 120
  [ -n "$(branch_of "$id")" ] || die "no branch was pushed"
  expect_eq "main is unchanged" "$(git --git-dir="$REMOTE" rev-parse refs/heads/main)" "$MAIN_SHA"
  expect_eq "subtitle" "$(task_json "$id" | jq -r .subtitle)" "Branch pushed"
  note "ok: the branch was pushed without a person"

  id="$(new_task "$PROJ" "$REPO_ID" "E2E Patch" "[e2e:s24b] No pull request")"
  wait_state "$id" completed "" 120
  expect_eq "stage and subtitle" "$(task_json "$id" | jq -r '.stage_label + ", " + .subtitle')" "All steps passed, Changes ready, not pushed"
  [ -z "$(branch_of "$id")" ] || die "a branch was pushed"
  curl -sS -D "$ROOT/s24.hdr" -o "$ROOT/task-$id.patch" -b "$JAR" -H "Origin: $URL" "$URL/api/tasks/$id/patch"
  grep -qi "^content-disposition: attachment; filename=\"\{0,1\}task-$id.patch" "$ROOT/s24.hdr" || die "headers of the patch: $(cat "$ROOT/s24.hdr")"
  grep -qi '^x-content-type-options: nosniff' "$ROOT/s24.hdr" || die "the patch lacks nosniff"
  sha="$(task_json "$id" | jq -r .base_sha)"
  expect_eq "the commit the page names" "$sha" "$MAIN_SHA"
  dir="$ROOT/s24-clone"
  git clone -q "$REMOTE" "$dir" && git -C "$dir" checkout -q "$sha" || die "cloning failed"
  git -C "$dir" apply --3way "$ROOT/task-$id.patch" >"$ROOT/s24.apply" 2>&1 || die "git apply --3way failed: $(cat "$ROOT/s24.apply")"
  expect_eq "the applied changes" "$(tail -n 1 "$dir/README.md")/$(cat "$dir/docs/s24.txt")" "changed by s24b/new"

  id="$(new_task "$PROJ" "$REPO_ID" "E2E Patch" "[e2e:s24say] Only talk")"
  wait_state "$id" failed "" 120
  expect_eq "an agent that only says something" "$(task_json "$id" | jq -r '.failure_code + ": " + .failure_message')" "no_changes: The agent finished without changing any files"
  expect_eq "the check did not run" "$(step_field "$id" test .attempt)" 0
}

scenario_25() {
  local id sha
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Two approvals" "[e2e:s25] Agree on the plan first")"
  wait_until 120 "the first approval" waits_at "$id" agree
  expect_eq "the plan" "$(task_json "$id" | jq -r .plan.title)" "The first plan"
  api_ok POST "/api/tasks/$id/send-back" '{"text":"e2e-replan: smaller, please."}' >/dev/null
  wait_until 120 "the second plan" bash -c "curl -s -b '$JAR' '$URL/api/tasks/$id' | jq -e '.human_reason==\"approval\" and .plan.title==\"The second plan\"'"
  expect_eq "Code did not run yet" "$(step_field "$id" code .attempt)" 0
  note "ok: Send back at the first approval returned to the plan"
  api POST "/api/tasks/$id/approve" '{"patch_sha256":"something"}'
  expect_eq "approving changes that do not exist -> HTTP" "$LAST_CODE" 409
  approve "$id"
  task_json "$id" | jq -e --arg t "Approved, Code starts" 'any(.events[]; .text==$t)' >/dev/null || die "the timeline does not say what comes next: $(task_json "$id" | jq -c '[.events[].text]')"
  wait_until 120 "the second approval" waits_at "$id" approve
  expect_eq "Code got the approved plan only" "$(seen "$id" s25-seen.txt | tr '\n' ' ')" "first-plan: 0 second-plan: 1 recode: 0 "
  [ -z "$(branch_of "$id")" ] || die "a branch exists before the second approval"
  sha="$(task_json "$id" | jq -r .patch_sha256)"
  api_ok POST "/api/tasks/$id/send-back" '{"text":"e2e-recode: once more."}' >/dev/null
  wait_until 120 "the second approval with new changes" bash -c "curl -s -b '$JAR' '$URL/api/tasks/$id' | jq -e --arg s '$sha' '.human_reason==\"approval\" and .patch_sha256!=\$s'"
  expect_eq "runs of plan and Code" "$(step_field "$id" plan .attempt) $(step_field "$id" code .attempt)" "2 2"
  seen "$id" s25-seen.txt | grep -q 'recode: [1-9]' || die "the note did not reach Code: $(seen "$id" s25-seen.txt)"
  note "ok: Send back at the second approval returned to Code"
  approve "$id"
  wait_state "$id" completed "" 60
  [ -n "$(branch_of "$id")" ] || die "no branch after the second approval"
}

# post_zip FILE: compares the farm with a ZIP; the answer is in $LAST
post_zip() { LAST_CODE="$(curl -sS -o "$LAST" -w '%{http_code}' -X POST -b "$JAR" -H "Origin: $URL" -H 'Content-Type: application/zip' --data-binary "@$1" "$URL/api/farm-files/check")"; }
get_farm() { # DIR: downloads the farm files and unpacks them
  rm -rf "$1" "$1.zip"; mkdir -p "$1"
  curl -fsS -o "$1.zip" -b "$JAR" -H "Origin: $URL" "$URL/api/farm-files" && unzip -q "$1.zip" -d "$1" || die "the download of the farm files failed"
}
edit_file() { sed "$2" "$1" >"$1.new" && mv "$1.new" "$1"; } # FILE SED_SCRIPT, without the -i that differs between systems

scenario_26() {
  local d="$ROOT/s26" id plan files old
  mkpipe 'name: E2E Files
# this comment must survive
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: demo}
  - {id: test, type: check, run: "echo the check says old"}
  - {id: review, type: reviewer, profile: demo, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
  mkpipe 'name: E2E Not needed
steps:
  - {id: code, type: agent, profile: demo}
'
  get_farm "$d"
  for f in README.md pipelines/README.md pipelines/default.yaml pipelines/e2e-files.yaml pipelines/research.yaml agents/coder.md agents/researcher.md texts/finish.md; do
    [ -f "$d/$f" ] || die "the download has no $f"
  done
  grep -rq -- "$SECRET_VALUE" "$d" && die "the value of a secret is in the farm files"
  grep -q '# this comment must survive' "$d/pipelines/e2e-files.yaml" || die "the pipeline lost its comment"
  ( cd "$d" && zip -qr ../s26-same.zip . ) && post_zip "$ROOT/s26-same.zip"
  expect_eq "the farm and its own files" "$LAST_CODE $(jq -r '[.items[].action] | unique | join(",")' "$LAST")" "200 same"

  edit_file "$d/pipelines/e2e-files.yaml" 's/the check says old/the check says new/'
  edit_file "$d/agents/reviewer.md" 's/^  files: read$/  files: scratch/'
  { echo 'E2E26-START: be brief.'; cat "$d/texts/start.md"; } >"$d/start.new" && mv "$d/start.new" "$d/texts/start.md"
  rm "$d/pipelines/e2e-not-needed.yaml"
  ( cd "$ROOT" && zip -qr s26-new.zip s26 ) # with a folder around the files, as GitHub packs them
  post_zip "$ROOT/s26-new.zip"; plan="$ROOT/s26.plan"; cp "$LAST" "$plan"
  expect_eq "the comparison" "$LAST_CODE $(jq -r '[.items[] | select(.action!="same") | .action + " " + .id] | sort | join(", ")' "$plan")" \
    "200 change agent:reviewer, change pipeline:E2E Files, change text:start, remove pipeline:E2E Not needed"
  expect_eq "the item that gets more rights" "$(jq -r '[.items[] | select(any(.warnings[]; .code=="files")) | .id] | join(",")' "$plan")" agent:reviewer
  note "ok: $(jq -r '.items[] | select(.id=="agent:reviewer") | .warnings[0].message' "$plan")"
  expect_eq "nothing has changed yet" "$(api_ok GET /api/agents | jq -r '.[] | select(.name=="reviewer") | .files')" read
  jq '{files, state, select:[.items[] | select(.action=="change") | .id]}' "$plan" >"$ROOT/s26.apply"
  expect_eq "applied" "$(api_ok POST /api/farm-files/apply "@$ROOT/s26.apply" | jq -r .applied)" 3
  expect_eq "the reviewer" "$(api_ok GET /api/agents | jq -r '.[] | select(.name=="reviewer") | .files')" scratch
  expect_eq "the pipeline that was not chosen is still there" "$(api_ok GET /api/pipelines | jq -r '[.[] | select(.name=="E2E Not needed")] | length')" 1
  api POST /api/farm-files/apply "@$ROOT/s26.apply"
  expect_eq "applying an old comparison" "$LAST_CODE $(jq -r .error "$LAST")" "409 farm_changed"

  id="$(new_task "$PROJ" "$REPO_ID" "E2E Files" "[e2e:s26] The next task")"
  wait_state "$id" needs_human approval 180
  expect_eq "the new text is in the prompt" "$(seen "$id" s26-seen.txt)" "marker: 1"
  log_has "$id" test "the check says new" || die "the check is the old one"
  expect_eq "the review ran with its new rights" "$(step_field "$id" review '.files + " " + .status')" "scratch passed"
  cancel_task "$id"

  old="$ROOT/s26-old"; get_farm "$old"
  get_farm "$d"
  edit_file "$d/agents/coder.md" 's/^effort: .*/effort: hi/'
  edit_file "$d/pipelines/e2e-files.yaml" 's/says new/says newer/'
  ( cd "$d" && zip -qr ../s26-bad.zip . ) && post_zip "$ROOT/s26-bad.zip"
  expect_eq "a file with an error" "$LAST_CODE $(jq -r '"\(.items|length) \(.state) " + ([.errors[] | "\(.file):\(.line)"] | join(","))' "$LAST")" "200 0  agents/coder.md:$(grep -n '^effort: hi' "$d/agents/coder.md" | cut -d: -f1)"
  note "ok: $(jq -r '.errors[0].message' "$LAST")"
  get_farm "$d"
  echo 'name: evil' >"$ROOT/evil"
  ( cd "$d" && zip -q ../s26-evil.zip -r . ../evil 2>/dev/null )
  unzip -l "$ROOT/s26-evil.zip" | grep -q ' \.\./evil$' || die "this zip program does not store ../evil"
  post_zip "$ROOT/s26-evil.zip"
  expect_eq "an entry ../evil" "$LAST_CODE $(jq -r '"\(.items|length) " + ([.errors[].file] | join(","))' "$LAST")" "200 0 ../evil"
  get_farm "$d"
  diff -r "$old" "$d" >/dev/null || die "a refused archive changed the farm: $(diff -r "$old" "$d" | head -5)"
  note "ok: the refused archives changed nothing"
  api_ok DELETE /api/agents/reviewer >/dev/null
  api_ok DELETE /api/texts/start >/dev/null
}

scenario_27() {
  local body id t1 t2 cl w
  body="$(api_ok GET /api/texts | jq -r '.[] | select(.key=="finish") | .body')"
  api PUT /api/texts/finish "$(jq -n --arg b "$body" '{body:($b | gsub("/farm/out/report.md"; "a report"))}')"
  expect_eq "a text without the name of the report file -> HTTP" "$LAST_CODE" 400
  jq -r .fields.body "$LAST" | grep -q 'The farm needs these words in the text: `/farm/out/report.md`' || die "the answer does not say what is missing: $(cat "$LAST")"
  api_ok PUT /api/texts/finish "$(jq -n --arg b "$body" '{body:($b + "\n\nE2E27-FINISH: thank you.")}')" >/dev/null
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s27] A changed shared text")"
  wait_state "$id" needs_human approval 120
  expect_eq "the changed text is in the prompt" "$(seen "$id" s27-seen.txt)" "marker: 1"
  cancel_task "$id"
  api_ok DELETE /api/texts/finish >/dev/null
  expect_eq "after the reset" "$(api_ok GET /api/texts | jq -r --arg b "$body" '.[] | select(.key=="finish") | "\(.changed) \(.body==$b)"')" "false true"

  hand_register e2e-r3 3
  w="$HAND_ID"
  expect_eq "a worker of revision 3" "$(api_ok GET "/api/workers/$w" | jq -r '"\(.update_required) \(.outdated)"')" "false true"
  api_ok GET "/api/workers/$w" | jq -e '.outdated_text | test("special file rights, such as Research")' >/dev/null || die "the note does not say what it cannot run: $(jq -r .outdated_text "$LAST")"
  t1="$(pinned_task "E2E Research" "[e2e:s22] Waits for a newer worker" "$w")"
  t2="$(pinned_task "E2E Quick" "[e2e:s2] Code for the old worker" "$w")"
  cl="$(curl -sS -X POST -H "Authorization: Bearer $HAND_KEY" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "it gets the Code step behind the Research step" "$(printf '%s' "$cl" | jq -r '"\(.assignment.task_id) \(.assignment.step.type)"')" "$t2 agent"
  cl="$(curl -sS -X POST -H "Authorization: Bearer $HAND_KEY" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "it is not given Research" "$(printf '%s' "$cl" | jq -r .assignment)/$(task_status "$t1")" null/queued
  note "Research: $(queued_text "$t1")"
  cancel_task "$t1"; cancel_task "$t2"
  api_ok DELETE "/api/workers/$w" >/dev/null
}

# llm_node NAME: the node's JSON from the dashboard API
llm_node() { api_ok GET /api/llm-nodes | jq -c --arg n "$1" '.[] | select(.name==$n)'; }
llm_field() { llm_node "$1" | jq -r "$2"; }
llm_is() { [ "$(llm_field "$1" "$2")" = "$3" ]; }
# the model ids loaded on the node, sorted, joined by commas
llm_loaded() { llm_field "$1" '[.loaded[].model] | sort | join(",")'; }
llm_loaded_is() { [ "$(llm_loaded "$1")" = "$2" ]; }
llm_cmd_ends() { # NAME STATE: the newest command is in this state
  [ "$(llm_field "$1" '.command.state // ""')" = "$2" ]
}

scenario_28() {
  local name=e2e-llm home="$ROOT/llm-home" sp tok sport pid
  command -v go >/dev/null 2>&1 || die "scenario 28 needs Go on this machine (it builds farm-llm and the fake Strata)"
  ( cd "$REPO/backend" && go build -o "$ROOT/bin/farm-llm" ./cmd/farm-llm && go build -o "$ROOT/bin/fakestrata" ../test/e2e/fakestrata.go ) || die "could not build farm-llm or the fake Strata"
  sport=""
  for _ in $(seq 1 50); do
    sp=$((20000 + RANDOM % 20000))
    if [ "$sp" != "$PORT" ] && ! curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$sp/"; then sport="$sp"; break; fi
  done
  [ -n "$sport" ] || die "no free port for the fake Strata"
  nohup "$ROOT/bin/fakestrata" "$sport" >"$ROOT/fakestrata.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-fakestrata"; disown
  wait_until 10 "the fake Strata" curl -sf "http://127.0.0.1:$sport/api/monitor"

  tok="$(api_ok POST /api/llm-tokens '{}' | jq -r .token)"
  case "$tok" in lreg_*) note "ok: a token for a model machine" ;; *) die "unexpected token: $tok" ;; esac
  "$ROOT/bin/farm-llm" setup --home "$home" --server "$URL" --token "$tok" --name "$name" --model-app strata --model-port "$sport" \
    --share-url "http://127.0.0.1:$sport" --no-autostart --no-start >"$ROOT/llm-setup.out" 2>&1 || die "farm-llm setup failed: $(cat "$ROOT/llm-setup.out")"
  nohup "$ROOT/bin/farm-llm" run --home "$home" >"$ROOT/llm-run.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-llm"; disown

  wait_until 40 "the node to report Strata ok" llm_is "$name" '.host + "/" + .host_kind + "/" + .status' ok/strata/online
  expect_eq "Strata can do everything" "$(llm_field "$name" '.can | "\(.installed) \(.load) \(.unload) \(.memory)"')" "true true true true"
  expect_eq "memory from the host" "$(llm_field "$name" '"\(.vram_total_gb) \(.ram_total_gb) \(.ram_used_gb)"')" "12 32 20.25"
  expect_eq "installed models" "$(llm_field "$name" '[.installed[] | "\(.model):\(.ready)"] | join(",")')" "qwen3-coder:true,llama3:true,busy:true,half:false"
  expect_eq "nothing loaded" "$(llm_loaded "$name")" ""
  expect_eq "sharing seen" "$(llm_field "$name" .share.state)" on

  local id; id="$(llm_field "$name" .id)"
  api POST "/api/llm-nodes/$id/load" '{"model":"half","keep":false}'
  expect_eq "a model that is not ready -> HTTP" "$LAST_CODE" 400
  expect_eq "the code" "$(jq -r .error "$LAST")" model_not_installed
  api POST "/api/llm-nodes/$id/unload" '{"model":"llama3"}'
  expect_eq "unloading what is not loaded -> HTTP" "$LAST_CODE" 400
  expect_eq "the code" "$(jq -r .error "$LAST")" model_not_loaded

  api_ok POST "/api/llm-nodes/$id/load" '{"model":"qwen3-coder","keep":false}' >/dev/null
  wait_until 60 "the first load" llm_loaded_is "$name" qwen3-coder
  wait_until 30 "the command done" llm_cmd_ends "$name" done
  expect_eq "one model loaded" "$(llm_loaded "$name")" qwen3-coder
  expect_eq "its worker command" "$(llm_field "$name" '.loaded[0].local_command' | grep -c -- "--local-model qwen3-coder-api --local-name local-")" 1
  expect_eq "auto command only with one model" "$(llm_field "$name" '.local_command' | grep -c -- "--local-model auto")" 1

  api_ok POST "/api/llm-nodes/$id/load" '{"model":"llama3","keep":true}' >/dev/null
  wait_until 60 "the load alongside" llm_loaded_is "$name" llama3,qwen3-coder
  wait_until 30 "the command done" llm_cmd_ends "$name" done
  expect_eq "the auto command is gone with two models" "$(llm_field "$name" '.local_command')" ""

  api_ok POST "/api/llm-nodes/$id/load" '{"model":"busy","keep":true}' >/dev/null
  wait_until 60 "the refusal" llm_cmd_ends "$name" failed
  llm_field "$name" .command.message | grep -q "active requests" || die "the host's refusal is not shown as is: $(llm_field "$name" .command.message)"
  expect_eq "nothing changed after the refusal" "$(llm_loaded "$name")" llama3,qwen3-coder

  api_ok POST "/api/llm-nodes/$id/unload" '{"model":"qwen3-coder"}' >/dev/null
  wait_until 60 "the unload" llm_loaded_is "$name" llama3
  wait_until 30 "the command done" llm_cmd_ends "$name" done
  expect_eq "the command was an unload" "$(llm_field "$name" .command.kind)" unload

  # the context length: saved per model of the list, validated, and sent with a load
  expect_eq "farm-llm says it can apply a context" "$(llm_field "$name" .can.context)" true
  api_ok PUT "/api/llm-nodes/$id/models" '{"models":["qwen3-coder"]}' >/dev/null
  api PUT "/api/llm-nodes/$id/model-context" '{"model":"qwen3-coder","context":100}'
  expect_eq "a context below 1024 -> HTTP" "$LAST_CODE" 400
  expect_eq "the field" "$(jq -r '.fields.context | length > 0' "$LAST")" true
  api_ok PUT "/api/llm-nodes/$id/model-context" '{"model":"qwen3-coder","context":32768}' >/dev/null
  expect_eq "the saved context" "$(llm_field "$name" '.models[] | select(.model == "qwen3-coder") | .context')" 32768
  expect_eq "Strata's levels reach the model list" "$(llm_field "$name" '.models[] | select(.model == "qwen3-coder") | .efforts | join(",")')" "low,medium,high"
  api POST "/api/llm-nodes/$id/load" '{"model":"qwen3-coder","keep":false,"context":100}'
  expect_eq "a load with a context below 1024 -> HTTP" "$LAST_CODE" 400
  # loaded with another context: Strata would say "already ready", so the node unloads it first
  api_ok POST "/api/llm-nodes/$id/load" '{"model":"llama3","keep":false,"context":65536}' >/dev/null
  wait_until 60 "the load with a context" llm_cmd_ends "$name" done
  expect_eq "loaded with the context asked" "$(llm_field "$name" '.loaded[0].context')" 65536
  api_ok POST "/api/llm-nodes/$id/load" '{"model":"llama3","keep":false,"context":131072}' >/dev/null
  wait_until 60 "the load with another context" llm_cmd_ends "$name" done
  expect_eq "loaded again with the other context" "$(llm_field "$name" '.loaded[0].context')" 131072
  # the host loads less than asked (Strata lowers it): the command still ends done, and the farm does not ask again
  api_ok POST "/api/llm-nodes/$id/load" '{"model":"llama3","keep":false,"context":200000}' >/dev/null
  wait_until 60 "the load of more than the host gives" llm_cmd_ends "$name" done
  expect_eq "the host's own number is shown" "$(llm_field "$name" '.loaded[0].context')" 131072
  # a refusal of the host is shown next to the command, as it is
  api_ok POST "/api/llm-nodes/$id/load" '{"model":"llama3","keep":false,"context":524288}' >/dev/null
  wait_until 60 "the refusal of the context" llm_cmd_ends "$name" failed
  llm_field "$name" .command.message | grep -q "at most 262144" || die "the host's words are not shown: $(llm_field "$name" .command.message)"

  kill -9 "$(cat "$ROOT/pid-llm")" 2>/dev/null; rm -f "$ROOT/pid-llm"
  wait_until 60 "the node to go offline" llm_is "$name" .status offline
  api POST "/api/llm-nodes/$id/load" '{"model":"qwen3-coder","keep":false}'
  expect_eq "a load while offline -> HTTP" "$LAST_CODE" 409
  expect_eq "the code" "$(jq -r .error "$LAST")" llm_offline

  api DELETE "/api/llm-nodes/$id"
  expect_eq "remove -> HTTP" "$LAST_CODE" 204
  expect_eq "gone from the list" "$(api_ok GET /api/llm-nodes | jq 'length')" 0
  kill -9 "$(cat "$ROOT/pid-fakestrata")" 2>/dev/null; rm -f "$ROOT/pid-fakestrata"
}

# a free port on this machine, not the farm's
free_port() {
  local p
  for _ in $(seq 1 50); do
    p=$((20000 + RANDOM % 20000))
    if [ "$p" != "$PORT" ] && ! curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$p/"; then printf '%s' "$p"; return 0; fi
  done
  return 1
}

# Ollama and a plain OpenAI-compatible server instead of Strata: the kind is found by looking, a model
# is loaded in the background, a kind that cannot load or unload is refused and does not offer it.
scenario_29() {
  local oname=e2e-ollama aname=e2e-openai ohome="$ROOT/llm-home-ollama" ahome="$ROOT/llm-home-openai" oport aport tok id
  command -v go >/dev/null 2>&1 || die "scenario 29 needs Go on this machine (it builds farm-llm and the fake servers)"
  ( cd "$REPO/backend" && go build -o "$ROOT/bin/farm-llm" ./cmd/farm-llm && go build -o "$ROOT/bin/fakeollama" ../test/e2e/fakeollama.go ) || die "could not build farm-llm or the fake Ollama"
  oport="$(free_port)" || die "no free port for the fake Ollama"
  nohup "$ROOT/bin/fakeollama" "$oport" >"$ROOT/fakeollama.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-fakeollama"; disown
  wait_until 10 "the fake Ollama" curl -sf "http://127.0.0.1:$oport/api/tags"

  api_ok POST /api/llm-tokens '{}' >/dev/null
  tok="$(jq -r .token "$LAST")"; local tid; tid="$(jq -r .id "$LAST")"
  # nothing on this port: setup says so and the token is not used up
  if "$ROOT/bin/farm-llm" setup --home "$ohome" --server "$URL" --token "$tok" --model-port "$(free_port)" --no-autostart --no-start >"$ROOT/llm-setup.out" 2>&1; then
    die "setup succeeded with no model server on the port"
  fi
  grep -q -- "--model-app" "$ROOT/llm-setup.out" && grep -q -- "--model-port" "$ROOT/llm-setup.out" || die "the error does not name the flags: $(cat "$ROOT/llm-setup.out")"
  expect_eq "the token is still waiting" "$(api_ok GET "/api/llm-tokens/$tid" | jq -r .status)" waiting
  # only the port: the kind is found by looking at it
  "$ROOT/bin/farm-llm" setup --home "$ohome" --server "$URL" --token "$tok" --name "$oname" --model-port "$oport" \
    --share-url "http://127.0.0.1:$oport" --no-autostart --no-start >"$ROOT/llm-setup.out" 2>&1 || die "farm-llm setup failed: $(cat "$ROOT/llm-setup.out")"
  grep -q "Ollama: running" "$ROOT/llm-setup.out" || die "setup did not find Ollama: $(cat "$ROOT/llm-setup.out")"
  nohup "$ROOT/bin/farm-llm" run --home "$ohome" >"$ROOT/llm-run-ollama.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-llm-ollama"; disown

  wait_until 40 "the node to report Ollama ok" llm_is "$oname" '.host + "/" + .host_kind + "/" + .status' ok/ollama/online
  id="$(llm_field "$oname" .id)"
  expect_eq "what Ollama can" "$(llm_field "$oname" '.can | "\(.installed) \(.load) \(.unload) \(.memory)"')" "true true true false"
  expect_eq "no memory is null, not zero" "$(llm_field "$oname" '"\(.vram_total_gb) \(.ram_total_gb)"')" "null null"
  expect_eq "installed models, no cloud model" "$(llm_field "$oname" '[.installed[] | "\(.model):\(.ready)"] | sort | join(",")')" "hf.co/org/m:Q4:true,llama3.1:8b:true"
  expect_eq "nothing loaded" "$(llm_loaded "$oname")" ""
  # the levels each model lists in /api/show; one without a thinking key has none
  api_ok PUT "/api/llm-nodes/$id/models" '{"models":["llama3.1:8b","hf.co/org/m:Q4"]}' >/dev/null
  wait_until 30 "the levels of the models" llm_is "$oname" '[.models[].efforts | join(",")] | join(" ")' " low,medium,high"

  api_ok POST "/api/llm-nodes/$id/load" '{"model":"llama3.1:8b","keep":true}' >/dev/null
  wait_until 60 "the first load" llm_loaded_is "$oname" "llama3.1:8b"
  wait_until 30 "the command done" llm_cmd_ends "$oname" done
  expect_eq "its worker command" "$(llm_field "$oname" '.loaded[0].local_command' | grep -c -- "--local-model llama3.1:8b --local-name local-llama3-1-8b")" 1
  api_ok POST "/api/llm-nodes/$id/load" '{"model":"hf.co/org/m:Q4","keep":false}' >/dev/null
  wait_until 60 "the replacing load" llm_loaded_is "$oname" "hf.co/org/m:Q4"
  wait_until 30 "the command done" llm_cmd_ends "$oname" done
  expect_eq "a model id with a slash and a colon gets a worker command" "$(llm_field "$oname" '.loaded[0].local_command' | grep -c -- "--local-model hf.co/org/m:Q4 ")" 1
  api_ok POST "/api/llm-nodes/$id/unload" '{"model":"hf.co/org/m:Q4"}' >/dev/null
  wait_until 60 "the unload" llm_loaded_is "$oname" ""
  wait_until 30 "the command done" llm_cmd_ends "$oname" done

  # a context: Ollama gets a copy of the model entry named -farmctxN (shared weights), loaded under that name
  expect_eq "farm-llm says it can apply a context" "$(llm_field "$oname" .can.context)" true
  api_ok POST "/api/llm-nodes/$id/load" '{"model":"llama3.1:8b","keep":false,"context":16384}' >/dev/null
  wait_until 60 "the load with a context" llm_loaded_is "$oname" "llama3.1:8b"
  wait_until 30 "the command done" llm_cmd_ends "$oname" done
  expect_eq "loaded under the name of the copy" "$(llm_field "$oname" '.loaded[0] | "\(.model) \(.api_model_id) \(.context)"')" "llama3.1:8b llama3.1:8b-farmctx16384 16384"
  expect_eq "the copy is not a model of its own" "$(llm_field "$oname" '[.installed[].model | select(contains("farmctx"))] | length')" 0
  api_ok POST "/api/llm-nodes/$id/unload" '{"model":"llama3.1:8b"}' >/dev/null
  wait_until 60 "the unload of the copy" llm_loaded_is "$oname" ""
  wait_until 30 "the command done" llm_cmd_ends "$oname" done

  # a plain OpenAI-compatible server: its models are listed, nothing can be loaded or unloaded
  aport="$(free_port)" || die "no free port for the fake OpenAI-compatible server"
  nohup "$ROOT/bin/fakeollama" "$aport" openai >"$ROOT/fakeopenai.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-fakeopenai"; disown
  wait_until 10 "the fake OpenAI-compatible server" curl -sf "http://127.0.0.1:$aport/v1/models"
  tok="$(api_ok POST /api/llm-tokens '{}' | jq -r .token)"
  "$ROOT/bin/farm-llm" setup --home "$ahome" --server "$URL" --token "$tok" --name "$aname" --model-app openai --model-port "$aport" \
    --share-url "http://127.0.0.1:$aport" --no-autostart --no-start >"$ROOT/llm-setup.out" 2>&1 || die "farm-llm setup failed: $(cat "$ROOT/llm-setup.out")"
  nohup "$ROOT/bin/farm-llm" run --home "$ahome" >"$ROOT/llm-run-openai.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-llm-openai"; disown
  wait_until 40 "the node to report ok" llm_is "$aname" '.host + "/" + .host_kind + "/" + .status' ok/openai/online
  local aid; aid="$(llm_field "$aname" .id)"
  expect_eq "what a plain server can" "$(llm_field "$aname" '.can | "\(.installed) \(.load) \(.unload) \(.memory)"')" "false false false false"
  expect_eq "its models are listed as loaded" "$(llm_loaded "$aname")" "hf.co/org/m:Q4,llama3.1:8b"
  expect_eq "nothing installed" "$(llm_field "$aname" '.installed | length')" 0
  api_ok PUT "/api/llm-nodes/$aid/models" '{"models":["llama3.1:8b"]}' >/dev/null
  expect_eq "a plain server offers no levels" "$(llm_field "$aname" '.models[0].efforts | length')" 0
  expect_eq "a worker command per model" "$(llm_field "$aname" '[.loaded[].local_command | select(. != "")] | length')" 2
  api POST "/api/llm-nodes/$aid/load" '{"model":"llama3.1:8b","keep":false}'
  expect_eq "load on a plain server -> HTTP" "$LAST_CODE" 400
  api POST "/api/llm-nodes/$aid/unload" '{"model":"llama3.1:8b"}'
  expect_eq "unload on a plain server -> HTTP" "$LAST_CODE" 400

  for f in pid-llm-ollama pid-llm-openai pid-fakeollama pid-fakeopenai; do kill -9 "$(cat "$ROOT/$f")" 2>/dev/null; rm -f "$ROOT/$f"; done
  api DELETE "/api/llm-nodes/$id"; expect_eq "remove -> HTTP" "$LAST_CODE" 204
  api DELETE "/api/llm-nodes/$aid"; expect_eq "remove -> HTTP" "$LAST_CODE" 204
}

# A step runs on a model of a model machine, on a worker the step names: the farm takes the machine for the
# task, loads the model by itself (no command on the worker), switches it for the next step, makes a second task
# wait, refuses a manual load meanwhile and lets the machine go when the task ends. The two workers are
# played by hand over the worker API (a real worker would start OpenCode, which this run does not have).
scenario_30() {
  local name=e2e-pc home="$ROOT/llm-home-pipeline" sp tok sport id w1 k1 w2 k2 w3 k3 hb iid pipe t1 t2 cl a sid
  command -v go >/dev/null 2>&1 || die "scenario 30 needs Go on this machine (it builds farm-llm and the fake Strata)"
  ( cd "$REPO/backend" && go build -o "$ROOT/bin/farm-llm" ./cmd/farm-llm && go build -o "$ROOT/bin/fakestrata" ../test/e2e/fakestrata.go ) || die "could not build farm-llm or the fake Strata"
  sport="$(free_port)" || die "no free port for the fake Strata"
  nohup "$ROOT/bin/fakestrata" "$sport" >"$ROOT/fakestrata30.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-fakestrata30"; disown
  wait_until 10 "the fake Strata" curl -sf "http://127.0.0.1:$sport/api/monitor"
  tok="$(api_ok POST /api/llm-tokens '{}' | jq -r .token)"
  "$ROOT/bin/farm-llm" setup --home "$home" --server "$URL" --token "$tok" --name "$name" --model-app strata --model-port "$sport" \
    --share-url "http://127.0.0.1:$sport" --no-autostart --no-start >"$ROOT/llm-setup30.out" 2>&1 || die "farm-llm setup failed: $(cat "$ROOT/llm-setup30.out")"
  nohup "$ROOT/bin/farm-llm" run --home "$home" >"$ROOT/llm-run30.out" 2>&1 </dev/null &
  echo $! >"$ROOT/pid-llm30"; disown
  wait_until 40 "the node to report Strata ok" llm_is "$name" '.host + "/" + .status' ok/online
  id="$(llm_field "$name" .id)"

  # the machine's list: installed, a name typed by hand, refused input
  api PUT "/api/llm-nodes/$id/models" '{"models":["qwen3-coder","llama3","typed-by-hand"]}'
  expect_eq "the list -> HTTP" "$LAST_CODE" 200
  expect_eq "states of the list" "$(jq -r '[.models[] | "\(.model):\(.state)"] | join(",")' "$LAST")" "qwen3-coder:installed,llama3:installed,busy:installed,typed-by-hand:missing"
  expect_eq "which are the machine's own and which were added" "$(jq -r '[.models[] | "\(.model):\(.saved)"] | join(",")' "$LAST")" "qwen3-coder:true,llama3:true,busy:false,typed-by-hand:true"
  expect_eq "levels of the list (a name the machine does not know has none)" "$(jq -r '[.models[] | .efforts | join("/")] | join(",")' "$LAST")" "low/medium/high,low/medium/high,low/medium/high,"
  # with nothing added the machine's own models are listed all the same, and a step may use one
  api PUT "/api/llm-nodes/$id/models" '{"models":[]}'
  expect_eq "an empty list of added names -> HTTP" "$LAST_CODE" 200
  expect_eq "the machine's own models need no setup" "$(jq -r '[.models[].model] | join(",")' "$LAST")" "qwen3-coder,llama3,busy"
  api PUT "/api/llm-nodes/$id/models" '{"models":["qwen3-coder","llama3","typed-by-hand"]}'
  expect_eq "the list again -> HTTP" "$LAST_CODE" 200
  api PUT "/api/llm-nodes/$id/models" '{"models":["a b"]}'
  expect_eq "a bad name -> HTTP" "$LAST_CODE" 400
  jq -e '.fields.models' "$LAST" >/dev/null || die "no fields.models: $(cat "$LAST")"
  expect_eq "free machine" "$(llm_field "$name" '.held_by')" null

  hand_register e2e-w1 5; w1="$HAND_ID"; k1="$HAND_KEY"
  hand_register e2e-w2 6; w2="$HAND_ID"; k2="$HAND_KEY" # revision 6: it takes a machine step with an effort
  # a name that is not in the list is refused when the task starts
  mkpipe 'name: E2E Machine Bad
steps:
  - {id: research, type: plan, machine: e2e-pc, model: not-in-the-list}'
  api POST /api/tasks "$(jq -n --argjson p "$PROJ" --argjson r "$REPO_ID" '{project_id:$p, repository_id:$r, pipeline_name:"E2E Machine Bad", description:"[e2e:s30] bad", done_when:"x"}')"
  expect_eq "a model not in the list -> HTTP" "$LAST_CODE" 400
  jq -e '.fields["steps.research.model"]' "$LAST" >/dev/null || die "no field on the step: $(cat "$LAST")"
  # a level the machine's model does not list is refused when the task starts, with the levels it takes
  mkpipe 'name: E2E Machine Effort
steps:
  - {id: research, type: plan, machine: e2e-pc, model: qwen3-coder, effort: xhigh}'
  api POST /api/tasks "$(jq -n --argjson p "$PROJ" --argjson r "$REPO_ID" '{project_id:$p, repository_id:$r, pipeline_name:"E2E Machine Effort", description:"[e2e:s30] effort", done_when:"x"}')"
  expect_eq "an effort the model does not list -> HTTP" "$LAST_CODE" 400
  jq -r '.fields["steps.research.effort"] // ""' "$LAST" | grep -q "It takes: low, medium, high" || die "no effort field with the levels: $(cat "$LAST")"
  mkpipe 'name: E2E Machines
steps:
  - {id: research, type: plan, worker: e2e-w1, machine: e2e-pc, model: qwen3-coder}
  - {id: answer, type: agent, component: analyst, worker: e2e-w2, machine: e2e-pc, model: llama3, profile: opencode, effort: high}'
  t1="$(new_task "$PROJ" "$REPO_ID" "E2E Machines" "[e2e:s30] first")"
  t2="$(new_task "$PROJ" "$REPO_ID" "E2E Machines" "[e2e:s30] second")"

  # the first claim takes the machine and asks for the model; the worker has nothing to do yet
  cl="$(curl -sS -X POST -H "Authorization: Bearer $k1" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "nothing to run while the model loads" "$(printf '%s' "$cl" | jq -r .assignment)" null
  expect_eq "the task holds the machine" "$(llm_field "$name" '.held_by.task_id')" "$t1"
  expect_eq "the second task is in the queue of the machine" "$(llm_field "$name" '[.waiting[].task_id] | join(",")')" "$t2"
  note "second task: $(queued_text "$t2")"
  expect_eq "why the second task waits" "$(queued_text "$t2")" "$name is in use by task #$t1"
  api POST "/api/llm-nodes/$id/load" '{"model":"llama3","keep":false}'
  expect_eq "a manual load while in use -> HTTP" "$LAST_CODE" 409
  expect_eq "the code" "$(jq -r .error "$LAST")" llm_in_use
  expect_eq "the words" "$(jq -r .message "$LAST")" "$name is in use by task #$t1. Release it first."
  wait_until 60 "the model to load" llm_loaded_is "$name" qwen3-coder
  wait_until 30 "the command done" llm_cmd_ends "$name" done
  expect_eq "the farm asked for it" "$(llm_field "$name" '"\(.command.kind) \(.command.model) \(.command.keep)"')" "load qwen3-coder false"

  # the assignment carries the share and the id on it; no profile or command is needed on the worker
  cl="$(curl -sS -X POST -H "Authorization: Bearer $k1" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "the first step" "$(printf '%s' "$cl" | jq -r '"\(.assignment.task_id) \(.assignment.step.key)"')" "$t1 research"
  expect_eq "assignment.local" "$(printf '%s' "$cl" | jq -c '.assignment.local')" "{\"endpoint\":\"http://127.0.0.1:$sport\",\"model\":\"qwen3-coder-api\",\"context\":32768,\"harness\":\"opencode\",\"effort\":\"\"}"
  sid="$(printf '%s' "$cl" | jq -r .assignment.step_id)"; a="$(printf '%s' "$cl" | jq -r .assignment.attempt)"
  # the other worker is not given a step pinned to the first one
  cl="$(curl -sS -X POST -H "Authorization: Bearer $k2" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "e2e-w2 gets nothing yet" "$(printf '%s' "$cl" | jq -r .assignment)" null
  expect_eq "still the first task's" "$(llm_field "$name" '.held_by.task_id')" "$t1"
  curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $k1" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data '{"outcome":"passed","duration_s":1,"log_size":0,"report":"# The plan\n## Summary\nDo it.","report_source":"file"}' "$URL/api/steps/$sid/result?attempt=$a" | grep -q 2 || die "the result of research was refused"

  # the second step needs the other model: the farm loads it (replacing the first) and keeps the machine
  cl="$(curl -sS -X POST -H "Authorization: Bearer $k2" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "model b is not loaded yet" "$(printf '%s' "$cl" | jq -r .assignment)" null
  wait_until 60 "model b" llm_loaded_is "$name" llama3
  expect_eq "still held between the steps" "$(llm_field "$name" '.held_by.task_id')" "$t1"
  cl="$(curl -sS -X POST -H "Authorization: Bearer $k2" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "the second step" "$(printf '%s' "$cl" | jq -r '"\(.assignment.task_id) \(.assignment.step.key) \(.assignment.local.model)"')" "$t1 answer llama3-api"
  expect_eq "the effort of the step reaches the worker" "$(printf '%s' "$cl" | jq -r .assignment.local.effort)" high
  sid="$(printf '%s' "$cl" | jq -r .assignment.step_id)"; a="$(printf '%s' "$cl" | jq -r .assignment.attempt)"
  curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $k2" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data '{"outcome":"passed","duration_s":1,"log_size":0,"report":"# The answer\n## Summary\nIt works.","report_source":"file"}' "$URL/api/steps/$sid/result?attempt=$a" | grep -q 2 || die "the result of answer was refused"
  wait_state "$t1" completed "" 30
  expect_eq "the machine is free after the task" "$(llm_field "$name" '.held_by')" null

  # the second task is next; the button lets the machine go
  cl="$(curl -sS -X POST -H "Authorization: Bearer $k1" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data '{}' "$URL/api/node/claim")"
  expect_eq "the second task takes the machine" "$(llm_field "$name" '.held_by.task_id')" "$t2"
  api_ok POST "/api/llm-nodes/$id/release" >/dev/null
  expect_eq "Release" "$(llm_field "$name" '.held_by')" null
  cancel_task "$t2"

  # Install to worker: llama3 is loaded now, so the farm knows its id on the share. A worker of revision 7 is
  # told in the answer of its heartbeat, does it and says so in the next one; the dashboard follows each step.
  hand_register e2e-w3 7; w3="$HAND_ID"; k3="$HAND_KEY"
  api POST "/api/workers/$w3/local-models" "$(jq -n --argjson m "$id" '{machine_id:$m, model:"llama3"}')"
  expect_eq "install -> HTTP" "$LAST_CODE" 202
  expect_eq "the request waits for the worker" "$(jq -r '.instructions[0] | "\(.kind) \(.profile) \(.machine) \(.state)"' "$LAST")" "add_local local-llama3-api $name pending"
  hb="$(hand_beat "$k3" '{}')"
  expect_eq "the heartbeat carries it" "$(printf '%s' "$hb" | jq -c '.instructions[0] | [.kind, .name, .endpoint, .model]')" "[\"add_local\",\"local-llama3-api\",\"http://127.0.0.1:$sport\",\"llama3-api\"]"
  expect_eq "it is given again until the worker answers" "$(hand_beat "$k3" '{}' | jq '.instructions | length')" 1
  iid="$(printf '%s' "$hb" | jq -r '.instructions[0].id')"
  expect_eq "the worker has it" "$(api_ok GET "/api/workers/$w3" | jq -r '.instructions[0].state')" sent
  hb="$(hand_beat "$k3" "$(jq -n --argjson i "$iid" '{instruction_results:[{id:$i,state:"done",message:""}]}')")"
  expect_eq "nothing is given after the result" "$(printf '%s' "$hb" | jq '.instructions | length')" 0
  expect_eq "done" "$(api_ok GET "/api/workers/$w3" | jq -r '.instructions[0].state')" done
  # the worker's next hello lists the profile: the dashboard knows which machine it came from
  curl -sS -o /dev/null -X POST -H "Authorization: Bearer $k3" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' \
    --data '{"os":"linux","arch":"amd64","node_version":"0.0.3","revision":7,"cores":4,"ram_total_mb":8000,"slots":2,"capabilities":["docker"],"profiles":[{"name":"demo","harness":"script","model":"","version":"1","auth":"none","status":"ready","available_in_s":null,"max_concurrent":2},{"name":"local-llama3-api","harness":"opencode","model":"llama3-api","version":"","auth":"none","status":"ready","available_in_s":null,"max_concurrent":1,"local":true}]}' "$URL/api/node/hello"
  expect_eq "the machine of the local model" "$(api_ok GET "/api/workers/$w3" | jq -r '[.profiles[] | select(.local)] | .[0] | "\(.name) \(.machine)"')" "local-llama3-api $name"
  # a model that is not loaded has no known id on Strata: refused next to the model, nothing is sent
  api POST "/api/workers/$w3/local-models" "$(jq -n --argjson m "$id" '{machine_id:$m, model:"qwen3-coder"}')"
  expect_eq "a model with no known id -> HTTP" "$LAST_CODE" 400
  jq -e '.fields.model' "$LAST" >/dev/null || die "no fields.model: $(cat "$LAST")"
  # Remove goes the same way; the worker's failure text is shown
  api DELETE "/api/workers/$w3/local-models/demo"
  expect_eq "a profile that is not a local model cannot be removed -> HTTP" "$LAST_CODE" 404
  api DELETE "/api/workers/$w3/local-models/local-llama3-api"
  expect_eq "remove -> HTTP" "$LAST_CODE" 202
  hb="$(hand_beat "$k3" '{}')"
  expect_eq "the remove reaches the worker" "$(printf '%s' "$hb" | jq -c '.instructions[0] | [.kind, .name, .endpoint]')" "[\"remove_local\",\"local-llama3-api\",\"\"]"
  iid="$(printf '%s' "$hb" | jq -r '.instructions[0].id')"
  hand_beat "$k3" "$(jq -n --argjson i "$iid" '{instruction_results:[{id:$i,state:"failed",message:"Docker is not running on this worker."}]}')" >/dev/null
  expect_eq "the failure is shown" "$(api_ok GET "/api/workers/$w3" | jq -r '.instructions[0] | "\(.state): \(.message)"')" "failed: Docker is not running on this worker."
  # a request can be cancelled before the worker takes it; a worker below revision 7 is told to update
  api POST "/api/workers/$w3/local-models" "$(jq -n --argjson m "$id" '{machine_id:$m, model:"llama3"}')"
  iid="$(jq -r '.instructions[0].id' "$LAST")"
  api DELETE "/api/workers/$w3/instructions/$iid"
  expect_eq "cancel -> HTTP" "$LAST_CODE" 200
  expect_eq "a cancelled request is not given" "$(hand_beat "$k3" '{}' | jq '.instructions | length')" 0
  api POST "/api/workers/$w1/local-models" "$(jq -n --argjson m "$id" '{machine_id:$m, model:"llama3"}')"
  expect_eq "a worker below revision 7 -> HTTP" "$LAST_CODE" 409
  expect_eq "the code" "$(jq -r .error "$LAST")" worker_update_required

  for f in pid-llm30 pid-fakestrata30; do kill -9 "$(cat "$ROOT/$f")" 2>/dev/null; rm -f "$ROOT/$f"; done
  api DELETE "/api/llm-nodes/$id"; expect_eq "remove -> HTTP" "$LAST_CODE" 204
  api_ok DELETE "/api/workers/$w1" >/dev/null; api_ok DELETE "/api/workers/$w2" >/dev/null; api_ok DELETE "/api/workers/$w3" >/dev/null
}

scenario_31() {
  local id sid text log
  text="$(api_ok GET /api/service-presets | jq -r '(if type=="array" then . else .items end)[] | select(.id=="postgres") | .compose')"
  [ -n "$text" ] || die "the service presets have no postgres"
  sid="$(api_ok POST "/api/projects/$PROJ/services" "$(jq -n --arg c "$text" '{name:"postgres", type:"started", kind:"postgres", note:"e2e", fields:[], compose:$c}')" | jq -r .id)"
  [ -n "$sid" ] && [ "$sid" != null ] || die "the service was not saved"
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Services" "[e2e:s31] Reach the database")"
  # the first run may pull postgres:17 on the worker
  wait_state "$id" completed "" 400
  log="$(step_log "$id" look)"
  printf '%s' "$log" | grep -q 'reached-postgres' || die "the check did not reach postgres by name: $log"
  printf '%s' "$log" | grep -q 'url=postgres://postgres:\*\*\*@postgres:5432/app' || die "DATABASE_URL is not set, or not masked: $log"
  printf '%s' "$log" | grep -q 'pw=\*\*\*' || die "FARM_PASSWORD is not set, or not masked: $log"
  printf '%s' "$log" | grep -Eq '[0-9a-f]{48}' && die "a password is in the step log: $log"
  note "ok: the check reached the service, the password is masked"
  # the password is made by the worker; the farm never has it
  [ "$(compose exec -T db pg_dump -U farm farm 2>/dev/null | grep -Ec 'postgres://postgres:[0-9a-f]{48}')" = 0 ] || die "a password of a started service is in the database"
  no_service_leftovers() {
    local w
    for w in a b; do
      [ -z "$(docker ps -aq --filter "label=farm.home=$(home_of "$w")")" ] || return 1
      [ -z "$(docker network ls -q --filter "label=farm.home=$(home_of "$w")")" ] || return 1
    done
  }
  wait_until 90 "no container or network left on the workers" no_service_leftovers
  note "ok: no service container and no network is left"
  api_ok DELETE "/api/projects/$PROJ/services/$sid" >/dev/null
}

# A step that already wrote a file is canceled: its changes reach the task, the task is retried from the same step with a
# message and a changed model for this task only, and the second run finds the file and the message.
scenario_32() {
  local id sid body detail branch
  id="$(new_task "$PROJ" "$REPO_ID" "E2E Quick" "[e2e:s32] Write a file, get canceled, start again with a message")"
  wait_until 120 "the first run to write its file" log_has "$id" code "E2E: s32 work written" 1
  api_ok POST "/api/tasks/$id/cancel" '{}' >/dev/null
  expect_eq "task status" "$(task_status "$id")" canceled
  # the worker kills the container, then sends the changes made so far
  has_s32_file() { api_ok GET "/api/tasks/$id/diff" | jq -e '.files[] | select(.path=="s32.txt")' >/dev/null; }
  wait_until 120 "the changes of the canceled step to show in the task's diff" has_s32_file
  note "ok: the diff of the canceled task has s32.txt"
  detail="$(task_json "$id")"
  printf '%s' "$detail" | jq -e '.actions == ["retry"] and .retry_from == ["code"]' >/dev/null || die "actions or retry_from: $(printf '%s' "$detail" | jq -c '[.actions, .retry_from]')"
  printf '%s' "$detail" | jq -e '.events[].text | select(startswith("The changes made so far were kept"))' >/dev/null || die "the timeline does not say the changes were kept"
  sid="$(step_id "$id" code)"
  api_ok GET "/api/tasks/$id/steps/$sid/log-times?attempt=1" | jq -e '.times | length >= 1 and (.[0][0] == 0)' >/dev/null || die "the log of the first run has no times"
  note "ok: retry is offered from code; the log has times"
  body="$(printf '%s' "$detail" | jq '{from:"code", text:"e2e-retry-text: also handle the empty case", time_limit_s:14400, pipeline:(.pipeline | .steps[0].model="e2e-model-32")}')"
  api_ok POST "/api/tasks/$id/retry" "$body" >/dev/null
  wait_state "$id" needs_human approval 240
  detail="$(task_json "$id")"
  printf '%s' "$detail" | jq -e '.time_limit_s == 14400 and (.retry_messages | length == 1) and (.events[].text | select(startswith("Retry: Code queued again: e2e-retry-text")))' >/dev/null || die "the retry is not in the task: $(printf '%s' "$detail" | jq -c '[.time_limit_s, .retry_messages]')"
  printf '%s' "$detail" | jq -e '.events[].text | select(startswith("Changed for this task: "))' >/dev/null || die "the timeline does not name the changed step"
  diff="$(api_ok GET "/api/tasks/$id/diff")"
  seen="$(printf '%s' "$diff" | jq -r '.files[] | select(.path=="s32-seen.txt") | .patch')"
  for want in '+file: 1' '+text: 1' '+work: 1' '+model: e2e-model-32'; do
    printf '%s' "$seen" | grep -qF -- "$want" || die "the second run did not see '$want': $seen"
  done
  printf '%s' "$diff" | jq -e '.files[] | select(.path=="s32.txt")' >/dev/null || die "the file of the first run is gone from the diff"
  note "ok: the second run found the file, the message, the work part and the new model"
  api_ok GET /api/pipelines | jq -e '(if type=="array" then . else .items end)[] | select(.name=="E2E Quick") | .yaml | contains("e2e-model-32") | not' >/dev/null || die "the saved pipeline was changed"
  api_ok GET "/api/tasks?limit=50" | jq -e --argjson i "$id" '.items[] | select(.id==$i) | .started_at != null and .run_time_s >= 0' >/dev/null || die "the list row has no start time"
  approve "$id"
  wait_state "$id" completed "" 120
  branch="$(branch_of "$id")"
  [ -n "$branch" ] || die "no branch was pushed"
  git --git-dir="$REMOTE" show "$branch:s32.txt" >/dev/null || die "the branch lacks the file of the first run"
  note "ok: pushed $branch with both files"
}

# ---------- run ----------
PASSED=""; FAILED=""
RESULT_LINES=""
for n in $ONLY; do
  title=""
  case "$n" in
    1) title="check fails once, review rejects once, approve, branch pushed" ;;
    2) title="approve: a stale checksum is refused, then the push starts at once" ;;
    3) title="agent asks a question, the answer reaches it" ;;
    4) title="secret printed by the agent is masked, stored nowhere, audited" ;;
    5) title="worker killed mid-step, retry on the other worker, stale attempt refused" ;;
    6) title="worker killed and restarted within the lease, log complete" ;;
    7) title="two small tasks overlap, the whole-worker task is not overtaken" ;;
    8) title="pause from each side, cancel a running task" ;;
    9) title="investigation: report, no code changes, no branch, send back reopens" ;;
    10) title="plan asks two questions, the one-slot worker takes another task, answers reach Code" ;;
    11) title="multi-line setup script with a secret and a multi-line check" ;;
    12) title="slots 1 to 2 through the API: two tasks overlap, no restart" ;;
    13) title="model, effort and skill arrive; a PNG is stored; a fake PNG is refused" ;;
    14) title="worker without revision: update required, no claim, heartbeat accepted" ;;
    15) title="two suggested facts, the secret masked; one approved, one rejected; the next prompt has only the approved one" ;;
    16) title="Set up project: two imports, the link refused, read-only workspace, nothing pushed" ;;
    17) title="test with script and prompt: script fails, tester asks for changes, then ok; a server started by the script answers" ;;
    18) title="the same test with blocking: false: the task reaches approval and shows the problem" ;;
    19) title="a changed Coder text and an offered skill reach the next prompt; reset brings the old text back" ;;
    20) title="editing one step of a commented pipeline changes one line; a task runs from it" ;;
    21) title="worker of revision 2: no update notice, an outdated note, it still gets a normal step" ;;
    22) title="Research: a read-only step whose report is the result; send back works" ;;
    23) title="an own component from a file: its text and what it receives; in use, switched off, deleted" ;;
    24) title="no approval: pushed without asking; no pull request: a patch that applies; no changes: failed" ;;
    25) title="two approvals: send back to the plan, then to the code" ;;
    26) title="the farm as files: download, change, compare, apply; errors and ../evil change nothing" ;;
    27) title="shared text: refused, changed, reset; a worker of revision 3 gets code, not Research" ;;
    28) title="LLM node on Strata: memory and models, load, load alongside, unload, a refusal, offline, remove" ;;
    29) title="LLM node on Ollama and on a plain OpenAI-compatible server: found by looking, load, unload, no load where it cannot" ;;
    30) title="a model machine per step: hold, load by the farm, switch, a second task waits, manual load refused, release; Install to worker and Remove" ;;
    31) title="Services: a check reaches the Postgres preset by name, the password is not in the log, nothing is left on the workers" ;;
    32) title="a canceled step keeps its changes; retry with a message and a changed model starts from them; the log has times" ;;
    *) echo "Unknown scenario '$n'" >&2; exit 2 ;;
  esac
  say "${B}Scenario $n: $title${Z}"
  start=$SECONDS
  ( set -e; "scenario_$n" )
  rc=$?
  if [ "$rc" = 0 ]; then
    RESULT_LINES="${RESULT_LINES}  PASSED  $n  $title ($((SECONDS - start)) s)"$'\n'; PASSED="$PASSED $n"
  else
    RESULT_LINES="${RESULT_LINES}  FAILED  $n  $title ($((SECONDS - start)) s)"$'\n'; FAILED="$FAILED $n"
  fi
  say ""
done

say "${B}Result${Z}"
printf '%s' "$RESULT_LINES"
if [ -n "$FAILED" ]; then
  say "${R}FAILED:${FAILED}${Z}"
  exit 1
fi
say "${G}All scenarios passed:${PASSED}${Z}"
