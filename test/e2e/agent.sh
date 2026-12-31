#!/bin/sh
# The scripted "agent" used by scripts/e2e.sh (the `script` harness). It is
# mounted read-only at /farm/harness/agent and gets the prompt on stdin. The
# task text carries a marker like [e2e:s1] that picks the behaviour, so one
# script plays the author and the reviewer for every scenario.
set -eu

prompt="$(cat)"
assign=/farm/in/assignment.json
attempt="$(grep -o '"attempt": *[0-9]*' "$assign" | head -1 | grep -o '[0-9]*$' || echo 1)"
stype="$(grep -o '"type": *"[a-z_]*"' "$assign" | head -1 | sed 's/.*"\([a-z_]*\)"$/\1/')"
scenario="$(printf '%s' "$prompt" | grep -o '\[e2e:[a-z0-9]*\]' | head -1 | tr -d '[]' | sed 's/^e2e://')"

echo "E2E agent: scenario=${scenario} type=${stype} attempt=${attempt}"
cd /workspace

# A test step with a prompt (round 2): the "tester". It looks at the page the step's
# script started, then answers like a reviewer. Scenarios 17 and 18.
if [ "$stype" = "check" ]; then
  answer=unreachable
  for _ in 1 2 3 4 5; do
    answer="$(wget -qO- -T 5 http://127.0.0.1:18099/ 2>/dev/null)" && break
    answer=unreachable
    sleep 1
  done
  echo "E2E tester: the site answered: $answer"
  mkdir -p /farm/out/artifacts
  printf '%s' 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg==' | base64 -d >/farm/out/artifacts/site.png
  if [ -f /workspace/notes.txt ]; then
    printf '{"verdict":"ok","remarks":"The page says: %s. The notes are there."}\n' "$answer" >/farm/out/review.json
  else
    printf '{"verdict":"changes","remarks":"The page says: %s. Add a notes.txt file, I could not find the notes."}\n' "$answer" >/farm/out/review.json
  fi
  echo "E2E tester wrote a verdict"
  exit 0
fi

if [ "$stype" = "reviewer" ]; then
  # Reject until the diff contains a CHANGELOG.md; then approve.
  if printf '%s' "$prompt" | grep -q '+++ b/CHANGELOG.md'; then
    printf '{"verdict":"ok","remarks":"Looks good."}\n' >/farm/out/review.json
  else
    printf '{"verdict":"changes","remarks":"Add a CHANGELOG.md entry for this change."}\n' >/farm/out/review.json
  fi
  echo "E2E reviewer wrote a verdict"
  exit 0
fi

case "$scenario" in
  s1)
    if printf '%s' "$prompt" | grep -q 'The reviewer asked for changes'; then
      echo "- added the feature" >CHANGELOG.md
    elif printf '%s' "$prompt" | grep -q 'The last check failed'; then
      echo fixed >feature.txt
    else
      echo broken >feature.txt
    fi
    ;;
  s2)
    echo "approve me" >s2.txt
    ;;
  s3)
    if printf '%s' "$prompt" | grep -q 'Your question was answered'; then
      printf '%s' "$prompt" | sed -n '/Your question was answered/,$p' >answer-seen.txt
      echo "E2E agent saw the answer"
    else
      printf 'Which colour should the button be?\n' >/farm/out/question.md
      echo "E2E agent asked a question"
    fi
    ;;
  s4)
    echo "E2E secret is: ${E2E_SECRET:-<unset>}"
    echo "done" >s4.txt
    ;;
  s5)
    echo "E2E: sleeping (attempt ${attempt})"
    if [ "$attempt" = "1" ]; then sleep 45; fi
    echo "worked on attempt ${attempt}" >s5.txt
    ;;
  s6)
    i=1
    while [ "$i" -le 14 ]; do echo "tick $i"; i=$((i + 1)); sleep 1; done
    echo "ticks done" >s6.txt
    ;;
  s7*)
    echo "START $(date +%s)"
    sleep 8
    echo "END $(date +%s)"
    echo "$scenario" >"$scenario.txt"
    ;;
  s8)
    echo "E2E: long job running"
    i=0
    while [ "$i" -lt 300 ]; do sleep 1; i=$((i + 1)); done
    echo "late" >s8.txt
    ;;
  s9)
    # an investigation: a report, no code change; after "send back" it changes a file
    if printf '%s' "$prompt" | grep -q 'The user sent the work back'; then
      echo "reopened" >s9.txt
    else
      cat >/farm/out/report.md <<'MD'
# Investigation of the e2e repository
## Summary
The repository holds one README. Nothing needs to change.
## Checks run
None.
## Not done
Nothing
MD
    fi
    ;;
  s10)
    if [ "$stype" = "plan" ]; then
      if printf '%s' "$prompt" | grep -q 'Your question was answered'; then
        cat >/farm/out/report.md <<'MD'
# E2E plan
## Summary
e2e-plan-token: paint the button.
MD
      else
        cat >/farm/out/question.md <<'MD'
## Which colour should the button be?
The design doc does not say.
Options:
- blue (recommended)
- red

## Which shape should the button be?
Options:
- round
- square
MD
        printf '# E2E plan draft\n## Summary\nwaiting for answers\n' >/farm/out/report.md
      fi
    else
      {
        echo "plan-token: $(printf '%s' "$prompt" | grep -c 'e2e-plan-token')"
        echo "answer-blue: $(printf '%s' "$prompt" | grep -c 'Answer: blue')"
        echo "answer-square: $(printf '%s' "$prompt" | grep -c 'Answer: square')"
      } >prompt-seen.txt
    fi
    ;;
  s11)
    echo "setup marker: $(cat /tmp/e2e-setup-marker 2>/dev/null || echo missing)"
    if printf '%s' "$prompt" | grep -q 'The last check failed'; then echo fixed >s11-fixed.txt; else echo first >s11-first.txt; fi
    ;;
  s12*)
    echo "START $(date +%s)"
    sleep 30
    echo "END $(date +%s)"
    echo "$scenario" >"$scenario.txt"
    ;;
  s13)
    echo "ASSIGN model=$(grep -o '"model": *"[^"]*"' "$assign" | head -1 | sed 's/.*: *"\(.*\)"/\1/')"
    echo "ASSIGN effort=$(grep -o '"effort": *"[^"]*"' "$assign" | head -1 | sed 's/.*: *"\(.*\)"/\1/')"
    echo "ASSIGN skill_name=$(grep -o '"name": *"e2e-skill"' "$assign" | head -1 | sed 's/.*: *"\(.*\)"/\1/')"
    echo "ASSIGN subagents_empty=$(grep -c '"subagents": \[\]' "$assign")"
    echo "SKILL FILE: $(head -c 60 /farm/in/skills/e2e-skill/SKILL.md 2>/dev/null | tr '\n' ' ')"
    printf '%s' "$prompt" | grep -q '/farm/in/skills/e2e-skill/SKILL.md' && echo "PROMPT names the skill file"
    mkdir -p /farm/out/artifacts
    printf '%s' 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg==' | base64 -d >/farm/out/artifacts/good.png
    printf 'this is not a png' >/farm/out/artifacts/fake.png
    echo "E2E: s13 window open"
    sleep 25
    echo "done" >s13.txt
    ;;
  s15)
    # the author suggests two facts; one holds the project secret and must arrive masked
    echo "done" >s15.txt
    printf '[{"text":"Migrations run with make migrate; the app does not run them at start.","updates":0},{"text":"The staging login uses the token %s and expires monthly.","updates":0}]\n' "${E2E_SECRET:-<unset>}" >/farm/out/facts.json
    ;;
  s15b)
    # a later task: which of the suggested facts did the prompt carry?
    {
      echo "has-approved: $(printf '%s' "$prompt" | grep -c 'make migrate')"
      echo "has-rejected: $(printf '%s' "$prompt" | grep -c 'expires monthly')"
      echo "has-summary: $(printf '%s' "$prompt" | grep -c 'e2e:s15\]')"
    } >s15b-seen.txt
    ;;
  s16)
    # "Set up project": the workspace is read-only; the agent names files, the worker reads them
    if echo hacked >/workspace/hacked.txt 2>/dev/null; then echo "E2E: workspace write WORKED"; else echo "E2E: workspace write refused"; fi
    cat >/farm/out/proposals.json <<'JSON'
[{"kind":"skill","path":".claude/skills/deploy/SKILL.md","note":"the repository's own skill"},
 {"kind":"agent","path":".claude/agents/db-expert.md","note":"the repository's own helper"},
 {"kind":"repo_rules","path":"AGENTS.md","note":"this one is a link to /etc/passwd and must be refused"}]
JSON
    cat >/farm/out/report.md <<'MD'
# Studied the e2e repository
## Summary
It has one skill and one helper.
## Decisions
None.
## Checks run
None.
## Not done
Nothing
## Details
Nothing more.
MD
    ;;
  s17|s18)
    # Code for a test with a script and a prompt: the script wants feature.txt fixed, the tester wants notes.txt
    if printf '%s' "$prompt" | grep -q 'found problems'; then
      echo "- notes" >notes.txt
    elif printf '%s' "$prompt" | grep -q 'The last check failed'; then
      echo fixed >feature.txt
    else
      echo broken >feature.txt
    fi
    ;;
  s19)
    {
      echo "custom-coder: $(printf '%s' "$prompt" | grep -c 'E2E-CODER-TEXT')"
      echo "builtin-coder: $(printf '%s' "$prompt" | grep -c 'You are the author of this change')"
      echo "offered-skill: $(printf '%s' "$prompt" | grep -c 'offer-skill/SKILL.md')"
    } >s19-seen.txt
    ;;
  s20)
    echo "s20" >s20.txt
    ;;
  s22)
    # Research: the component may not change files, its report is the result. A report file is needed: this
    # program has no "last message".
    if echo hacked 2>/dev/null >/workspace/hacked.txt; then echo "E2E: workspace write WORKED"; else echo "E2E: workspace write refused"; fi
    printf '%s' "$prompt" | grep -q 'You are answering a question, not changing the project' && echo "E2E: the prompt has the text of the Analyst"
    title="The first answer"
    if printf '%s' "$prompt" | grep -q 'e2e-more-detail'; then title="The second answer"; echo "E2E: the note is in the prompt"; fi
    cat >/farm/out/report.md <<MD
# $title
## Summary
The repository holds one README.
## Details
README.md, line 1.
## Not done
Nothing
MD
    ;;
  s23*)
    {
      echo "own-text: $(printf '%s' "$prompt" | grep -c 'E2E-OWN-CODER')"
      echo "builtin-coder: $(printf '%s' "$prompt" | grep -c 'You are the author of this change')"
      echo "has-fact: $(printf '%s' "$prompt" | grep -c 'e2e-memory-fact')"
    } >s23-seen.txt
    ;;
  s24say)
    echo "I looked at everything and it is fine."
    ;;
  s24*)
    echo "changed by $scenario" >>README.md
    mkdir -p docs && echo "new" >docs/s24.txt
    ;;
  s25)
    # plan, approve, code, approve, pull request; each step says which remark it got
    if [ "$stype" = "plan" ]; then
      token=first
      if printf '%s' "$prompt" | grep -q 'e2e-replan'; then token=second; fi
      printf '# The %s plan\n## Summary\ne2e-plan-%s: write one file.\n' "$token" "$token" >/farm/out/report.md
    else
      {
        echo "first-plan: $(printf '%s' "$prompt" | grep -c 'e2e-plan-first')"
        echo "second-plan: $(printf '%s' "$prompt" | grep -c 'e2e-plan-second')"
        echo "recode: $(printf '%s' "$prompt" | grep -c 'e2e-recode')"
      } >s25-seen.txt
    fi
    ;;
  s26)
    echo "marker: $(printf '%s' "$prompt" | grep -c 'E2E26-START')" >s26-seen.txt
    echo "- s26" >CHANGELOG.md
    ;;
  s27)
    echo "marker: $(printf '%s' "$prompt" | grep -c 'E2E27-FINISH')" >s27-seen.txt
    ;;
  s32)
    if printf '%s' "$prompt" | grep -q 'e2e-retry-text'; then
      # the second run: the file of the first one, the message and the new model must be here
      {
        echo "file: $(test -f s32.txt && echo 1 || echo 0)"
        echo "text: $(printf '%s' "$prompt" | grep -c 'e2e-retry-text')"
        echo "work: $(printf '%s' "$prompt" | grep -c 'Work already done in this task')"
        echo "model: $(grep -o '"model": *"[^"]*"' "$assign" | head -1 | sed 's/.*: *"\(.*\)"/\1/')"
      } >s32-seen.txt
    else
      echo "worked" >s32.txt
      echo "E2E: s32 work written"
      sleep 300
    fi
    ;;
  *)
    echo "E2E agent: unknown scenario '${scenario}'" >&2
    exit 1
    ;;
esac
echo "E2E agent finished"
