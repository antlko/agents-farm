#!/usr/bin/env bash
# The "Mac Studio" worker of the demo farm (scripts/demo.sh), played over the worker protocol.
#
# Steps that run on a model of a model machine need OpenCode and a real model server, which the
# demo does not have. So one worker, mac-studio, is played by this script, as scenario 30 of
# scripts/e2e.sh plays its workers: it registers, says hello, sends heartbeats, claims the steps
# that are pinned to it (a plan on one model, a review on another), uploads a log and a result
# that were written by hand (not by any model), and goes on. The farm itself does the rest for
# real: it holds the model machine for the task, asks it to load the model and switches it.
#
#   puppet.sh URL KEY_FILE      (the file holds the node key: fnk_...)
set -uo pipefail
URL="$1"; KEY="$(cat "$2")"
STATE="$(dirname "$2")/puppet-state"; mkdir -p "$STATE"
RS=$'\036'
HDR=(-H "Authorization: Bearer $KEY" -H 'X-Farm-Protocol: 1' -H 'Content-Type: application/json')
START=$SECONDS

post() { local b="${2-}"; [ -n "$b" ] || b='{}'; curl -sS -X POST "${HDR[@]}" --data "$b" "$URL$1"; }

hello() {
  post /api/node/hello '{"os":"darwin","arch":"arm64","node_version":"0.6.0","cores":12,"ram_total_mb":65536,"slots":1,"docker_cpus":8,"docker_memory_mb":16384,"revision":6,"capabilities":["docker","local_repos"],"profiles":[]}' >/dev/null
}
beat() { # [running step json]
  local steps="${1:-}"
  [ -n "$steps" ] || steps='[]'
  post /api/node/heartbeat "$(jq -n --argjson s "$steps" --argjson u "$((SECONDS - START))" '{state:"ready",uptime_s:$u,ram_free_mb:41200,disk_free_mb:612000,steps:$s,problems:[]}')" >/dev/null
}

rec() { printf '%s%s %s\n' "$RS" "$1" "$2"; } # kind text

# the log of a plan step, by topic
plan_log() {
  case "$1" in
    freeship)
      rec s "model qwen3-coder-30b-a3b (local, 65,536 tokens of context)"
      rec m "I will read how shipping is computed before I plan the change."
      rec t "Grep shipping_cents"
      rec o $'storefront/cart.py:27:        return subtotal - discount + pricing.shipping_cents(subtotal - discount)\nstorefront/pricing.py:11:def shipping_cents(subtotal_cents):\ntests/test_pricing.py:11:        self.assertEqual(pricing.shipping_cents(0), 0)'
      rec t "Read storefront/pricing.py"
      rec m "Shipping is a flat 4.90 EUR for any cart that is not empty, and the cart already passes the subtotal after the coupon. One condition in shipping_cents() is enough; no caller changes."
      rec t "Write /farm/out/report.md"
      ;;
    coupon)
      rec s "model qwen3-coder-30b-a3b (local, 65,536 tokens of context)"
      rec m "A 500 on a bad coupon means an exception that nobody catches. I will follow the coupon from the API to the price."
      rec t "Grep COUPONS"
      rec o $'storefront/pricing.py:7:COUPONS = {\nstorefront/pricing.py:17:    coupon = COUPONS[code]'
      rec t "Read storefront/api.py"
      rec m "post_checkout() calls cart.total_cents() with no error handling around the coupon. COUPONS[code] raises KeyError for an unknown code, and the expiry date in the table is never looked at."
      rec t "Write /farm/out/report.md"
      ;;
    *)
      rec s "model qwen3-coder-30b-a3b (local, 65,536 tokens of context)"
      rec m "I will read the code around the task and write a short plan."
      rec t "Write /farm/out/report.md"
      ;;
  esac
}

plan_report() {
  case "$1" in
    freeship) cat <<'MD'
# Plan: free shipping from 50 EUR
## Summary
Make `shipping_cents()` return 0 when the goods are worth 50.00 EUR or more. The cart already passes the subtotal after the coupon, so the limit counts what the customer really pays.
## Steps
1. `storefront/pricing.py`: add `FREE_SHIPPING_FROM_CENTS = 5000` and use it in `shipping_cents()`.
2. `tests/test_pricing.py`: test 49.99 EUR (pays shipping) and 50.00 EUR (free); test that the limit is checked after a coupon.
3. `CHANGELOG.md`: one line under "Unreleased".
## Checks
`python3 -m unittest discover -s tests -t .` must stay green. The existing coupon test uses the tote bag (59.00 EUR) and will cross the limit: use a cheaper product there.
## Assumptions
- The limit is the same in every country; the shop has one shipping rate today.
- 50.00 EUR is inclusive: "50 EUR or more".
MD
      ;;
    coupon) cat <<'MD'
# Plan: a bad coupon answers 422, not 500
## Summary
Unknown coupons raise `KeyError` and expired ones are accepted. Introduce one exception for "this code cannot be used", raise it in `pricing.discount_cents()`, and turn it into a 422 with a readable message in `api.post_checkout()`.
## Steps
1. `storefront/pricing.py`: `CouponError(ValueError)`; `.get()` instead of `[]`; compare `expires` with today (injectable for tests).
2. `storefront/api.py`: catch `CouponError`, answer `422 {"error": ..., "field": "coupon"}`.
3. `tests/test_api.py`: unknown code, expired code, valid code.
4. `CHANGELOG.md`.
## Checks
`python3 -m unittest discover -s tests -t .`
## Assumptions
- The message is shown to the customer as it is, so it names the code and the expiry day and nothing internal.
- An expired code is refused even though it used to work by accident.
MD
      ;;
    *) printf '# Plan\n## Summary\nRead the code around the task, make the smallest change, and test it.\n## Steps\n1. Change the code.\n2. Add a test.\n## Checks\nRun the unit tests.\n## Assumptions\nNone.\n' ;;
  esac
}

review_log() {
  rec s "model devstral-small-24b (local, 65,536 tokens of context)"
  rec m "I will read the diff and then the tests that cover it."
  rec t "Bash git diff --stat"
  rec o $' storefront/pricing.py | 6 ++++--\n tests/test_pricing.py   | 15 +++++++++++++--\n CHANGELOG.md            | 2 +-\n 3 files changed'
  rec t "Read storefront/pricing.py"
  rec m "The change is small and the boundary is tested on both sides."
}

review_verdict() { # topic task_id -> JSON
  local n
  n="$(( $(cat "$STATE/review-$2" 2>/dev/null || echo 0) + 1 ))"; echo "$n" >"$STATE/review-$2"
  case "$1" in
    coupon)
      if [ "$n" = 1 ]; then
        jq -n '{verdict:"changes",remarks:"Two gaps. (1) Nothing tests the last valid day: the comparison is `today > expires`, so a coupon must still work on its expiry day. Add a test for it. (2) Codes are compared exactly, so `welcome10` and `WELCOME10 ` (a trailing space from a copy and paste) are refused as unknown. Strip and upper-case the code before the lookup."}'
      else
        jq -n '{verdict:"ok",remarks:"Both points are fixed: the last valid day is tested, and codes are normalised before the lookup. The messages are short and safe to show to a customer."}'
      fi ;;
    freeship) jq -n '{verdict:"ok",remarks:"The limit is a named constant, it is inclusive as the task says, and the tests cover 49.99 and 50.00 EUR and the case with a coupon. The coupon test that used the tote bag was moved to a cheaper product, which is the right call."}' ;;
    *) jq -n '{verdict:"ok",remarks:"Looks good. Small change, tested."}' ;;
  esac
}

claim_loop() {
  local cl a sid at tid topic stype desc rep out off=0 running
  while true; do
    beat
    cl="$(post /api/node/claim 2>/dev/null)" || { sleep 3; continue; }
    a="$(printf '%s' "$cl" | jq -c '.assignment // empty' 2>/dev/null)"
    if [ -z "$a" ]; then sleep 3; continue; fi
    sid="$(printf '%s' "$a" | jq -r .step_id)"; at="$(printf '%s' "$a" | jq -r .attempt)"; tid="$(printf '%s' "$a" | jq -r .task_id)"
    stype="$(printf '%s' "$a" | jq -r .step.type)"
    desc="$(printf '%s' "$a" | jq -r .prompt | awk '/^# Task$/{on=1} /^## Done when$/{on=0} on')"
    topic=other
    case "$desc" in *"ship for free"*) topic=freeship ;; *"unknown or expired coupon"*) topic=coupon ;; esac
    running="$(jq -n --argjson s "$sid" --argjson a "$at" '[{step_id:$s,attempt:$a,phase:"agent",slots:1,running_s:2,idle_s:0}]')"
    beat "$running"
    post "/api/steps/$sid/started?attempt=$at" '{"base_sha":""}' >/dev/null
    off=0
    # the log in three parts, a few seconds apart, like a model that is thinking
    local bytes third pos=0 f="$STATE/chunk"
    if [ "$stype" = plan ]; then plan_log "$topic" >"$f"; else review_log >"$f"; fi
    bytes="$(wc -c <"$f" | tr -d ' ')"; third=$(( bytes / 3 + 1 ))
    while [ "$pos" -lt "$bytes" ]; do
      out="$(tail -c +$((pos + 1)) "$f" | head -c "$third" | curl -sS -X POST "${HDR[@]}" --data-binary @- "$URL/api/steps/$sid/logs?attempt=$at&offset=$off")"
      off="$(printf '%s' "$out" | jq -r '.next_offset // empty')"
      [ -n "$off" ] || off=$bytes
      pos=$((pos + third))
      beat "$running"; sleep 2
    done
    if [ "$stype" = plan ]; then
      rep="$(plan_report "$topic")"
      post "/api/steps/$sid/result?attempt=$at" "$(jq -n --arg r "$rep" --argjson ls "$off" --arg m "qwen3-coder-30b-a3b" \
        '{outcome:"passed",duration_s:9,log_size:$ls,report:$r,report_source:"file",model:$m,usage:{input_tokens:18420,output_tokens:2310,cost_usd:0}}')" >/dev/null
    else
      post "/api/steps/$sid/result?attempt=$at" "$(jq -n --argjson rv "$(review_verdict "$topic" "$tid")" --argjson ls "$off" --arg m "devstral-small-24b" \
        '{outcome:"passed",duration_s:8,log_size:$ls,review:$rv,model:$m,usage:{input_tokens:9650,output_tokens:880,cost_usd:0}}')" >/dev/null
    fi
    beat
  done
}

hello
claim_loop
