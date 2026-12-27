#!/usr/bin/env bash
# A real, throwaway farm with believable work in it, for screenshots and demos.
#
#   scripts/demo.sh up      build and start it, seed it, print the address and the login (takes 5 to 10 minutes
#                           the first time: the server image is built; later runs reuse the Docker cache)
#   scripts/demo.sh status  say whether it runs and where
#   scripts/demo.sh down    remove everything it created (containers, volumes, image, workers, temp files)
#
# What is real: the server and Postgres (Docker Compose project farm-demo-<pid>, a free port, never 8080),
# three workers (two real `farm-node` programs, each with its own --home, no service installed, and one
# played over the worker protocol, see scripts/demo/puppet.sh), the steps in Docker containers, the
# tests, the git branches and merge requests, the model machine program (`farm-llm`).
# What is scripted: the "agent" (scripts/demo/agent.sh, no model, never claude or codex), the model
# machine's server (scripts/demo/fakestrata.go), the git host (scripts/demo/fakegit.go, a small
# GitLab look-alike named git.acme.internal) and the worker mac-studio (steps on a model of the machine).
# Nothing leaves this computer. It does not touch another farm (compose project agents-farm, port 8080).
#
# Needs: docker (running), git, go, curl, jq, openssl.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
POINTER="/tmp/farm-demo.current"
RUNNER_IMAGE="farm-demo-runner:1"
GIT_NAME="git.acme.internal"

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then R=$'\033[31m'; G=$'\033[32m'; B=$'\033[1m'; Z=$'\033[0m'; else R=""; G=""; B=""; Z=""; fi
say() { printf '%s\n' "$*"; }
die() { printf '%sFAIL: %s%s\n' "$R" "$*" "$Z" >&2; exit 1; }

# ---------------------------------------------------------------- down
down() {
  [ -f "$POINTER" ] || { say "No demo farm is registered ($POINTER is missing)."; return 0; }
  local root; root="$(cat "$POINTER")"
  [ -d "$root" ] || { say "The folder $root is gone; forgetting the demo farm."; rm -f "$POINTER"; return 0; }
  # shellcheck disable=SC1091
  . "$root/info.env"
  say "Stopping the demo farm $PROJECT ..."
  for f in "$root"/pid-*; do [ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null; done
  sleep 1
  for f in "$root"/pid-*; do [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null; done
  docker ps -a --filter "label=farm.home" --format '{{.ID}} {{.Label "farm.home"}}' 2>/dev/null |
    while read -r id home; do case "$home" in "$root"/*) docker rm -f "$id" >/dev/null 2>&1 ;; esac; done
  docker network ls --filter "label=farm.home" --format '{{.ID}} {{.Label "farm.home"}}' 2>/dev/null |
    while read -r id home; do case "$home" in "$root"/*) docker network rm "$id" >/dev/null 2>&1 ;; esac; done
  docker compose -p "$PROJECT" --env-file "$root/compose.env" -f "$REPO/docker-compose.yml" -f "$root/compose.override.yml" down -v --remove-orphans >/dev/null 2>&1
  docker rmi "agent-farm:$TAG" >/dev/null 2>&1
  rm -rf "$root"
  rm -f "$POINTER"
  say "Removed. (The small image $RUNNER_IMAGE stays as a cache; remove it with: docker rmi $RUNNER_IMAGE)"
}

status() {
  [ -f "$POINTER" ] || { say "No demo farm is registered."; return 1; }
  local root; root="$(cat "$POINTER")"
  [ -f "$root/info.env" ] || { say "No demo farm is registered."; return 1; }
  # shellcheck disable=SC1091
  . "$root/info.env"
  if curl -fsS -o /dev/null --max-time 3 "$URL/healthz"; then say "The demo farm runs."; else say "The demo farm does not answer."; fi
  say "  address:  $URL"
  say "  email:    $EMAIL"
  say "  password: $PASSWORD"
  say "  folder:   $root"
  say "  stop it:  scripts/demo.sh down"
}

case "${1:-}" in
  down) down; exit 0 ;;
  status) status; exit $? ;;
  up) ;;
  *) say "usage: scripts/demo.sh up|status|down"; exit 2 ;;
esac

# ---------------------------------------------------------------- prerequisites
for t in docker git go curl jq openssl; do
  command -v "$t" >/dev/null 2>&1 || { echo "Missing tool: $t. Install it and run again." >&2; exit 2; }
done
docker info >/dev/null 2>&1 || { echo "Docker is not running. Start Docker Desktop (or the Docker service) and run again." >&2; exit 2; }
if [ -f "$POINTER" ] && [ -d "$(cat "$POINTER")" ]; then
  echo "A demo farm already exists. Run: scripts/demo.sh status   or   scripts/demo.sh down" >&2; exit 2
fi

ROOT="$(mktemp -d "/tmp/farm-demo.XXXXXX")" || exit 2
ROOT="$(cd "$ROOT" && pwd -P)"
PROJECT="farm-demo-$$"
TAG="demo-$$"
mkdir -p "$ROOT/bin" "$ROOT/home-1" "$ROOT/home-2" "$ROOT/git" "$ROOT/seed"
printf '%s\n' "$ROOT" >"$POINTER"
UPOK=0
trap 'rc=$?; if [ "$rc" != 0 ] && [ "$UPOK" != 1 ] && [ "${DEMO_KEEP:-}" = 1 ]; then echo "${R}The demo farm did not come up (exit $rc). DEMO_KEEP=1: left in place, look at $ROOT; remove it with scripts/demo.sh down.${Z}" >&2; elif [ "$rc" != 0 ] && [ "$UPOK" != 1 ]; then echo "${R}The demo farm did not come up (exit $rc). Cleaning up.${Z}" >&2; tail -n 20 "$ROOT"/*.log 2>/dev/null | tail -n 40 >&2; [ -f "$ROOT/info.env" ] || { echo "PROJECT=$PROJECT"; echo "TAG=$TAG"; } >"$ROOT/info.env"; "${BASH_SOURCE[0]}" down >&2; fi' EXIT
trap 'exit 130' INT TERM

free_port() {
  local p
  for _ in $(seq 1 60); do
    p=$((20000 + RANDOM % 20000))
    if ! curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$p/"; then printf '%s' "$p"; return 0; fi
  done
  return 1
}
PORT="$(free_port)" || die "no free port"
GITPORT=8929
curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$GITPORT/" && GITPORT="$(free_port)"
SPORT="$(free_port)"
URL="http://127.0.0.1:$PORT"
GITBASE="http://$GIT_NAME:$GITPORT"
SETUP_CODE="demo-$(openssl rand -hex 8)"
EMAIL="admin@acme.example"
PASSWORD="demo-$(openssl rand -hex 6)"

cat >"$ROOT/compose.env" <<ENV
PUBLIC_URL=$URL
MASTER_KEY=$(openssl rand -base64 32)
POSTGRES_PASSWORD=$(openssl rand -hex 12)
ADMIN_SETUP_TOKEN=$SETUP_CODE
HOST_PORT=$PORT
UNDO_SECONDS=3
SLOT_CPUS=1
SLOT_MEMORY_MB=2048
APP_TAG=$TAG
ENV
chmod 600 "$ROOT/compose.env"
# the server finds the git host by its name; the host program listens on 127.0.0.1 of this computer
cat >"$ROOT/compose.override.yml" <<YML
services:
  server:
    extra_hosts:
      - "$GIT_NAME:host-gateway"
YML
cat >"$ROOT/info.env" <<INFO
PROJECT=$PROJECT
TAG=$TAG
URL=$URL
EMAIL=$EMAIL
PASSWORD=$PASSWORD
GITBASE=$GITBASE
INFO
compose() { docker compose -p "$PROJECT" --env-file "$ROOT/compose.env" -f "$REPO/docker-compose.yml" -f "$ROOT/compose.override.yml" "$@"; }

# ---------------------------------------------------------------- helpers
JAR="$ROOT/cookies"; LAST="$ROOT/last.body"; LAST_CODE=""
api() {
  local m="$1" p="$2" b="${3:-}"
  if [ -n "$b" ]; then
    LAST_CODE="$(curl -sS -o "$LAST" -w '%{http_code}' -X "$m" -b "$JAR" -c "$JAR" -H "Origin: $URL" -H 'Content-Type: application/json' --data "$b" "$URL$p")"
  else
    LAST_CODE="$(curl -sS -o "$LAST" -w '%{http_code}' -X "$m" -b "$JAR" -c "$JAR" -H "Origin: $URL" "$URL$p")"
  fi
}
api_ok() { api "$@"; case "$LAST_CODE" in 2*) cat "$LAST" ;; *) die "$1 $2 answered $LAST_CODE: $(head -c 500 "$LAST")" ;; esac; }
wait_until() { local t="$1" what="$2"; shift 2; local end=$((SECONDS + t)); while ! "$@" >/dev/null 2>&1; do [ "$SECONDS" -ge "$end" ] && die "timed out after ${t}s waiting for: $what"; sleep 1; done; }
task_json() { api_ok GET "/api/tasks/$1"; }
in_state() { local j; j="$(task_json "$1")" || return 1; [ "$(printf '%s' "$j" | jq -r .status)" = "$2" ] && { [ -z "${3:-}" ] || [ "$(printf '%s' "$j" | jq -r '.human_reason // ""')" = "$3" ]; }; }
wait_state() { wait_until "${4:-300}" "task $1 to be $2${3:+/$3}" in_state "$1" "$2" "${3:-}"; }
new_task() { # PROJECT REPO PIPELINE "description" "done when"
  api_ok POST /api/tasks "$(jq -n --argjson p "$1" --argjson r "$2" --arg pl "$3" --arg d "$4" --arg w "$5" \
    '{project_id:$p, repository_id:$r, pipeline_name:$pl, description:$d, done_when:$w}')" | jq -r .id
}
approve() { local sha; sha="$(task_json "$1" | jq -r '.patch_sha256 // ""')"; api_ok POST "/api/tasks/$1/approve" "$(jq -n --arg s "$sha" '{patch_sha256:$s}')" >/dev/null; }
mkpipe() { api_ok POST /api/pipelines "$(jq -n --arg y "$1" '{yaml:$y}')" >/dev/null; }
llm_node() { api_ok GET /api/llm-nodes | jq -c --arg n "$1" '.[] | select(.name==$n)'; }
llm_is() { [ "$(llm_node "$1" | jq -r "$2")" = "$3" ]; }

# ---------------------------------------------------------------- the server
say "${B}Agent Farm demo${Z}  (project $PROJECT, port $PORT, folder $ROOT)"
say "Building the server image (the first build takes a few minutes) ..."
compose build server >"$ROOT/build.log" 2>&1 || { tail -n 30 "$ROOT/build.log"; die "docker compose build failed"; }
compose up -d --wait >"$ROOT/up.log" 2>&1 || { tail -n 30 "$ROOT/up.log"; die "docker compose up failed"; }
say "Server is up at $URL"

if ! docker image inspect "$RUNNER_IMAGE" >/dev/null 2>&1; then
  say "Building the small runner image $RUNNER_IMAGE (python and git; needs the internet once) ..."
  printf 'FROM python:3.12-alpine\nRUN apk add --no-cache git\n' | docker build -q -t "$RUNNER_IMAGE" -f - "$ROOT/bin" >/dev/null || die "could not build $RUNNER_IMAGE"
fi
DOCKER_HOST_VALUE="${DOCKER_HOST:-$(docker context inspect --format '{{.Endpoints.docker.Host}}' 2>/dev/null)}"
[ -n "$DOCKER_HOST_VALUE" ] || die "could not find the Docker daemon address"

say "Building the helper programs (farm-llm, the model host and the git host) ..."
( cd "$REPO/backend" && go build -o "$ROOT/bin/farm-llm" ./cmd/farm-llm ) || die "could not build farm-llm"
go build -o "$ROOT/bin/fakestrata" "$REPO/scripts/demo/fakestrata.go" || die "could not build the fake Strata"
go build -o "$ROOT/bin/fakegit" "$REPO/scripts/demo/fakegit.go" || die "could not build the fake git host"

# ---------------------------------------------------------------- git host and repositories
seed_repo() { # DIR_IN_SCRIPTS_DEMO_REPOS GROUP/NAME  "commit message 1" ... (history of three commits)
  local src="$REPO/scripts/demo/repos/$1" path="$2" bare="$ROOT/git/$2.git" work="$ROOT/seed/$1"
  mkdir -p "$(dirname "$bare")"
  git init -q --bare -b main "$bare"
  git init -q -b main "$work"
  # three commits so the history looks lived in: README, the code, the tests
  ( cd "$work" || exit 1
    export GIT_AUTHOR_NAME="Acme Dev Team" GIT_AUTHOR_EMAIL="dev@acme.example" GIT_COMMITTER_NAME="Acme Dev Team" GIT_COMMITTER_EMAIL="dev@acme.example"
    cp "$src/README.md" . && git add . && GIT_AUTHOR_DATE="2026-02-02T09:12:00" GIT_COMMITTER_DATE="2026-02-02T09:12:00" git commit -q -m "Start the project"
    for d in "$src"/*/; do [ "$(basename "$d")" = tests ] || cp -R "${d%/}" .; done; git add . && GIT_AUTHOR_DATE="2026-02-09T14:40:00" GIT_COMMITTER_DATE="2026-02-09T14:40:00" git commit -q -m "Add the first modules"
    cp -R "$src"/. . && git add . && GIT_AUTHOR_DATE="2026-02-16T11:05:00" GIT_COMMITTER_DATE="2026-02-16T11:05:00" git commit -q -m "Add tests and a changelog"
    git push -q "$bare" main )
}
seed_repo storefront shop/storefront
seed_repo invoices billing/invoices
seed_repo status-page ops/status-page
nohup "$ROOT/bin/fakegit" "$ROOT/git" "$GITPORT" "$GIT_NAME" >"$ROOT/fakegit.log" 2>&1 </dev/null &
echo $! >"$ROOT/pid-fakegit"; disown
wait_until 10 "the git host" curl -sf -x "http://127.0.0.1:$GITPORT" "$GITBASE/api/v4/user"

# ---------------------------------------------------------------- admin and workers
say "Creating the admin account ..."
api_ok POST /api/setup "$(jq -n --arg c "$SETUP_CODE" --arg e "$EMAIL" --arg p "$PASSWORD" '{setup_code:$c,email:$e,name:"Demo Admin",password:$p}')" >/dev/null
api GET /api/session; [ "$(jq -r .state "$LAST")" = signed_in ] || die "not signed in after setup"

home_of() { printf '%s/home-%s/.farm-node' "$ROOT" "$1"; }
# a worker runs with the git host's proxy variables: the host name git.acme.internal exists only for the server
start_node() {
  local w="$1"
  ( cd "$ROOT" || exit 1
    HOME="$ROOT/home-$w" FARM_NODE_HOME="$(home_of "$w")" DOCKER_HOST="$DOCKER_HOST_VALUE" \
      http_proxy="http://127.0.0.1:$GITPORT" HTTP_PROXY="http://127.0.0.1:$GITPORT" no_proxy="127.0.0.1,localhost" NO_PROXY="127.0.0.1,localhost" \
      nohup "$ROOT/home-$w/.local/bin/farm-node" run >>"$ROOT/node-$w.log" 2>&1 </dev/null &
    echo $! >"$ROOT/pid-node-$w" )
}
install_worker() { # 1|2 NAME SLOTS
  local w="$1" name="$2" slots="$3" tok
  tok="$(api_ok POST /api/worker-tokens | jq -r .token)"
  curl -fsSL "$URL/install.sh" |
    env HOME="$ROOT/home-$w" FARM_NODE_HOME="$(home_of "$w")" DOCKER_HOST="$DOCKER_HOST_VALUE" NO_COLOR=1 \
      sh -s -- --token "$tok" --yes --no-service --name "$name" --slots "$slots" --min-free-disk-gb 1 \
        --agents "coder=$REPO/scripts/demo/agent.sh" --runner-image "$RUNNER_IMAGE" \
      >"$ROOT/install-$w.log" 2>&1 || { tail -n 25 "$ROOT/install-$w.log"; die "install failed for worker $name"; }
  [ -x "$ROOT/home-$w/.local/bin/farm-node" ] || die "install.sh did not install farm-node"
  start_node "$w"
}
say "Installing the workers ci-runner-01 (3 slots) and ci-runner-02 (2 slots) through /install.sh ..."
install_worker 1 ci-runner-01 3
install_worker 2 ci-runner-02 2
worker_id() { api_ok GET /api/workers | jq -r --arg n "$1" '(if type=="array" then . else .items end)[] | select(.name==$n) | .id'; }
worker_online() { local s; s="$(api_ok GET "/api/workers/$(worker_id "$1")" | jq -r .status)"; [ -n "$s" ] && [ "$s" != offline ]; }
wait_until 90 "worker ci-runner-01" worker_online ci-runner-01
wait_until 90 "worker ci-runner-02" worker_online ci-runner-02

# the third worker: played over the protocol (a laptop that runs steps on the model machine)
tok="$(api_ok POST /api/worker-tokens | jq -r .token)"
reg="$(curl -sS -X POST -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json' --data "$(jq -n --arg t "$tok" '{token:$t,name:"mac-studio",os:"darwin",arch:"arm64",node_version:"0.6.0"}')" "$URL/api/node/register")"
printf '%s' "$reg" | jq -r .node_key >"$ROOT/puppet.key"
[ "$(cat "$ROOT/puppet.key")" != null ] || die "could not register mac-studio: $reg"
nohup "$REPO/scripts/demo/puppet.sh" "$URL" "$ROOT/puppet.key" >"$ROOT/puppet.log" 2>&1 </dev/null &
echo $! >"$ROOT/pid-puppet"; disown
wait_until 60 "worker mac-studio" worker_online mac-studio

# ---------------------------------------------------------------- the model machine
nohup "$ROOT/bin/fakestrata" "$SPORT" >"$ROOT/fakestrata.log" 2>&1 </dev/null &
echo $! >"$ROOT/pid-fakestrata"; disown
wait_until 10 "the model host" curl -sf "http://127.0.0.1:$SPORT/api/monitor"
tok="$(api_ok POST /api/llm-tokens '{}' | jq -r .token)"
"$ROOT/bin/farm-llm" setup --home "$ROOT/llm-home" --server "$URL" --token "$tok" --name gpu-box --model-app strata --model-port "$SPORT" \
  --share-port "$SPORT" --share-url "http://127.0.0.1:$SPORT" --no-autostart --no-start >"$ROOT/llm-setup.log" 2>&1 || { cat "$ROOT/llm-setup.log"; die "farm-llm setup failed"; }
nohup "$ROOT/bin/farm-llm" run --home "$ROOT/llm-home" >"$ROOT/llm-run.log" 2>&1 </dev/null &
echo $! >"$ROOT/pid-llm"; disown
wait_until 60 "the model machine" llm_is gpu-box '.status' online
LLM_ID="$(llm_node gpu-box | jq -r .id)"
api_ok PUT "/api/llm-nodes/$LLM_ID/models" '{"models":["qwen3-coder-30b-a3b","devstral-small-24b","gpt-oss-20b"]}' >/dev/null
api_ok PUT "/api/llm-nodes/$LLM_ID/model-context" '{"model":"qwen3-coder-30b-a3b","context":65536}' >/dev/null
api_ok PUT "/api/llm-nodes/$LLM_ID/model-context" '{"model":"devstral-small-24b","context":65536}' >/dev/null
api_ok PUT "/api/llm-nodes/$LLM_ID/model-context" '{"model":"gpt-oss-20b","context":32768}' >/dev/null
# the model that is loaded when the PC starts: the farm shows what the host reports
wait_until 30 "a loaded model" bash -c "[ \"\$(curl -sf -b '$JAR' -H 'Origin: $URL' '$URL/api/llm-nodes' | jq -r '.[0].loaded | length')\" -ge 1 ]"

# ---------------------------------------------------------------- git account, pipelines, projects
api_ok POST /api/git-accounts "$(jq -n --arg b "$GITBASE" '{provider:"gitlab",base_url:$b,name:"Acme GitLab",token:"glpat-demo-0000000000000000"}')" >/dev/null
ACC="$(api_ok GET /api/git-accounts | jq -r '.[0].id')"

mkpipe 'name: Planned feature
description: A local model plans, the agent codes, tests run, a second local model reviews, you approve, then a pull request.
on_node_lost: ask
steps:
  - {id: plan, type: plan, worker: mac-studio, machine: gpu-box, model: qwen3-coder-30b-a3b}
  - {id: code, type: agent, profile: coder}
  - id: tests
    type: check
    name: Unit tests
    worker: ci-runner-02
    run: python3 -m unittest discover -s tests -t . -v
    on_fail: {goto: code, max: 2}
  - {id: review, type: reviewer, worker: mac-studio, machine: gpu-box, model: devstral-small-24b, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request, worker: ci-runner-01}
'
mkpipe 'name: Fix and review
description: Code, tests, a review, your approval, then a pull request.
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: coder}
  - id: tests
    type: check
    name: Unit tests
    run: python3 -m unittest discover -s tests -t . -v
    on_fail: {goto: code, max: 2}
  - {id: review, type: reviewer, profile: coder, on_reject: {goto: code, max: 1}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
'
mkpipe 'name: Find the cause
description: "An agent that only reads. The report is the result, no code changes."
on_node_lost: ask
steps:
  - {id: research, name: Find the cause, type: agent, component: analyst, profile: coder}
'

# the played worker only takes what is pinned to it, so the projects that have no model step do not offer it
W1="$(worker_id ci-runner-01)"; W2="$(worker_id ci-runner-02)"
proj() { # NAME COLOR GROUP/NAME INSTRUCTIONS [ALL_WORKERS true|false]
  api_ok POST /api/projects "$(jq -n --arg n "$1" --arg c "$2" --arg u "$GITBASE/$3.git" --arg i "$4" --argjson a "$ACC" --argjson all "${5:-true}" --argjson w "[$W1,$W2]" \
    '{name:$n, color:$c, instructions:$i, all_workers:$all, worker_ids:(if $all then [] else $w end), max_tasks:6, repositories:[{url:$u, base_branch:"main", token:"", git_account_id:$a}]}')"
}
P1="$(proj "Storefront" "#2f6fed" shop/storefront "Python 3 with the standard library only. Amounts are integer cents. Every change comes with a test, and the changelog gets one line.")"
P2="$(proj "Invoices" "#12805c" billing/invoices "Python 3 with the standard library only. Money is integer cents, never floats. Do not change the invoice number format without being asked." false)"
P3="$(proj "Status page" "#b8742a" ops/status-page "Python 3 with the standard library only. Times are naive UTC datetimes." false)"
P1ID="$(printf '%s' "$P1" | jq -r .id)"; R1="$(printf '%s' "$P1" | jq -r '.repositories[0].id')"
P2ID="$(printf '%s' "$P2" | jq -r .id)"; R2="$(printf '%s' "$P2" | jq -r '.repositories[0].id')"
P3ID="$(printf '%s' "$P3" | jq -r .id)"; R3="$(printf '%s' "$P3" | jq -r '.repositories[0].id')"
pipe_id() { api_ok GET /api/pipelines | jq -r --arg n "$1" '(if type=="array" then . else .items end)[] | select(.name==$n) | .id'; }
api_ok PATCH "/api/projects/$P1ID" "$(jq -n --argjson d "$(pipe_id 'Planned feature')" '{default_pipeline_id:$d}')" >/dev/null
api_ok PATCH "/api/projects/$P2ID" "$(jq -n --argjson d "$(pipe_id 'Fix and review')" '{default_pipeline_id:$d}')" >/dev/null
api_ok PATCH "/api/projects/$P3ID" "$(jq -n --argjson d "$(pipe_id 'Find the cause')" '{default_pipeline_id:$d}')" >/dev/null

# ---------------------------------------------------------------- the work
say "Running the tasks (a few minutes) ..."
D_RESEARCH='Why is the uptime bar for today empty after midnight?

Every night, for about an hour after midnight, the status page shows an empty bar for today. It fills itself later. Please find out why. Do not change any code, I want the reason and a suggestion.'
D_VAT='Round VAT per line, not on the invoice total

At the moment VAT is worked out on the sum of the lines per rate. Our accountant wants it rounded per line, then summed, so the total always equals the printed lines.'
D_RENUMBER='Restart invoice numbers every January

Invoice numbers should start again at 0001 every January: INV-2027-0001 after INV-2026-0310. Today the count runs on across years.'
D_SHIP='Free shipping from 50 EUR

Orders of 50 EUR or more should ship for free. Today every order pays 4.90 EUR shipping. Make the limit a named constant and test both sides of it.'
D_COUPON='Bad coupon codes crash checkout

Checkout crashes with a 500 when a customer types an unknown or expired coupon code. Return a 422 with a short message the shop can show, and keep valid coupons working.'
D_CACHE='Speed up product search

Product search is slow at peak and the same queries come in again and again. Cache the results in memory for 60 seconds.'
D_WISH='Wishlist for customers

Customers should be able to save a product to a wishlist and list their saved products. Keep it in memory for now, same as the cart.'

T_RESEARCH="$(new_task "$P3ID" "$R3" "Find the cause" "$D_RESEARCH" "The reason is explained with the lines of code involved.")"
T_VAT="$(new_task "$P2ID" "$R2" "Fix and review" "$D_VAT" "VAT is rounded per line and a test shows the difference.")"
wait_state "$T_RESEARCH" completed "" 300
wait_state "$T_VAT" needs_human approval 300
approve "$T_VAT"
wait_state "$T_VAT" completed "" 120
say "  #$T_RESEARCH report ready, #$T_VAT completed"

T_RENUMBER="$(new_task "$P2ID" "$R2" "Fix and review" "$D_RENUMBER" "The count restarts in a new year and the tests say so.")"
wait_until 300 "the renumber task to stop" bash -c "s=\$(curl -sf -b '$JAR' -H 'Origin: $URL' '$URL/api/tasks/$T_RENUMBER' | jq -r .status); [ \"\$s\" = failed ] || [ \"\$s\" = needs_human ]"
say "  #$T_RENUMBER is $(task_json "$T_RENUMBER" | jq -r '.status + " / " + (.human_reason // "") + " / " + (.stage_label // "")')"

T_SHIP="$(new_task "$P1ID" "$R1" "Planned feature" "$D_SHIP" "A cart of 50 EUR or more pays no shipping and the tests cover both sides.")"
wait_state "$T_SHIP" needs_human approval 400
approve "$T_SHIP"
wait_state "$T_SHIP" completed "" 120
say "  #$T_SHIP completed with a merge request"

T_COUPON="$(new_task "$P1ID" "$R1" "Planned feature" "$D_COUPON" "A bad coupon answers 422 with a message, valid coupons still work.")"
wait_state "$T_COUPON" needs_human approval 600
say "  #$T_COUPON waits for approval"

T_CACHE="$(new_task "$P1ID" "$R1" "Planned feature" "$D_CACHE" "Repeated searches are served from memory for 60 seconds.")"
wait_until 300 "the cache task to run" in_state "$T_CACHE" running
T_WISH="$(new_task "$P1ID" "$R1" "Planned feature" "$D_WISH" "A customer can save and list products.")"
sleep 8
say "  #$T_CACHE runs, #$T_WISH waits: $(task_json "$T_WISH" | jq -r '.status + " / " + (.queue_reason // "")')"

printf 'SPORT=%s\n' "$SPORT" >>"$ROOT/info.env"
printf 'T_RESEARCH=%s\nT_VAT=%s\nT_RENUMBER=%s\nT_SHIP=%s\nT_COUPON=%s\nT_CACHE=%s\nT_WISH=%s\nLLM_ID=%s\nP1=%s\nP2=%s\nP3=%s\n' \
  "$T_RESEARCH" "$T_VAT" "$T_RENUMBER" "$T_SHIP" "$T_COUPON" "$T_CACHE" "$T_WISH" "$LLM_ID" "$P1ID" "$P2ID" "$P3ID" >>"$ROOT/info.env"
UPOK=1
say ""
say "${G}${B}The demo farm is running.${Z}"
say "  address:   $URL"
say "  email:     $EMAIL"
say "  password:  $PASSWORD"
say "  pictures:  node scripts/screenshots.mjs        (writes docs/images/*.png)"
say "  stop it:   scripts/demo.sh down"
