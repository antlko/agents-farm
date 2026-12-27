#!/bin/sh
# The scripted "agent" of the demo farm (scripts/demo.sh). Like test/e2e/agent.sh it is mounted
# read-only in the step's container (profile "coder"), gets the prompt on stdin and the
# assignment in /farm/in/assignment.json. It never calls a model: each task of the demo is
# recognised by a phrase of its description and the script plays the work the task asks for,
# with real edits to the real checkout, real test runs and a report written from those runs.
# Everything printed is the log of the step.
set -eu

prompt="$(cat)"
assign=/farm/in/assignment.json
attempt="$(grep -o '"attempt": *[0-9]*' "$assign" | head -1 | grep -o '[0-9]*$' || echo 1)"
stype="$(grep -o '"type": *"[a-z_]*"' "$assign" | head -1 | sed 's/.*"\([a-z_]*\)"$/\1/')"
has() { printf '%s' "$prompt" | grep -q -- "$1"; }
# the task is the "# Task" section of the prompt; other sections (memory of earlier tasks, plan) must not pick the topic
task="$(printf '%s\n' "$prompt" | sed -n '/^# Task$/,/^## Done when$/p')"
intask() { printf '%s' "$task" | grep -q -- "$1"; }

topic=unknown
intask 'ship for free' && topic=freeship
intask 'unknown or expired coupon' && topic=coupon
intask 'Product search is slow' && topic=cache
intask 'start again at 0001' && topic=renumber
intask 'rounded per line' && topic=vat
intask 'empty bar for today' && topic=emptybar

PACE="${DEMO_PACE:-0.5}"
say() { printf '%s\n' "$*"; sleep "$PACE"; }
tool() { printf '> %s\n' "$*"; sleep "$PACE"; }
shown() { sed 's/^/    /'; sleep "$PACE"; }

cd /workspace

# ------------------------------------------------------------------------------------------
# Reviewer of the "Quick fix" pipeline: it reads the real diff of the step before
# ------------------------------------------------------------------------------------------
if [ "$stype" = "reviewer" ]; then
  say "I will read the change as it is in the workspace, then the tests around it."
  tool "Bash git diff --stat"
  git diff --stat HEAD 2>/dev/null | shown || true
  case "$topic" in
    vat)
      tool "Read invoices/models.py"
      tool "Read tests/test_models.py"
      say "VAT is now rounded on every line and then summed. The per-rate grouping is gone, so there is no dead code left."
      say "The new test uses three identical lines of 10.50 EUR: 3 x 2.00 = 6.00 EUR per line against 5.99 EUR on the total. It fails on the old code, so it really tests the change."
      tool "Bash python3 -m unittest discover -s tests -t ."
      python3 -m unittest discover -s tests -t . 2>&1 | tail -3 | shown
      printf '%s\n' '{"verdict":"ok","remarks":"The rounding is now per line, as the task asks. The new test fails on the old code and passes on the new one. One note, not blocking: invoices that were already sent keep their old totals, because nothing recalculates stored invoices. Say so in the release notes."}' >/farm/out/review.json
      ;;
    *)
      say "Nothing in this change worries me."
      printf '%s\n' '{"verdict":"ok","remarks":"Looks good."}' >/farm/out/review.json
      ;;
  esac
  say "Verdict written."
  exit 0
fi

# ------------------------------------------------------------------------------------------
# Research: a read-only step whose report is the result
# ------------------------------------------------------------------------------------------
if [ "$topic" = emptybar ]; then
  say "The question is why today's bar is empty for a while after midnight. I will start at the code that builds the bar."
  tool "Grep today_bar|day_window ."
  git grep -n -E 'today_bar|day_window' -- '*.py' | shown
  tool "Read status/uptime.py"
  say "today_bar() asks day_window() for the range and keeps the probes inside it. day_window() ends one hour before now, so between 00:00 and 01:00 the end is before the start (the start is midnight today)."
  say "Let me prove it with a probe result from 00:20."
  tool "Bash python3 (a probe at 00:20, now = 00:30)"
  python3 - <<'PY' | shown
from datetime import datetime
from status import uptime
now = datetime(2026, 3, 10, 0, 30)
probes = [(datetime(2026, 3, 10, 0, m), True) for m in range(0, 30)]
start, end = uptime.day_window(now)
print("window:", start.time(), "->", end.time())
print("today_bar:", uptime.today_bar(probes, now))
now = datetime(2026, 3, 10, 1, 30)
print("at 01:30, today_bar:", uptime.today_bar(probes, now))
PY
  tool "Read status/chart.py"
  say "bar_height(None) is 0, so a day without data is drawn as an empty slot. That is the empty bar on the page."
  tool "Bash git log --oneline -n 5 -- status/uptime.py"
  git log --oneline -n 5 -- status/uptime.py | shown || true
  cat >/farm/out/report.md <<'MD'
# Today's bar is empty from 00:00 to 01:00 because its window is empty
## Summary
The status page draws "no data" for today during the first hour after midnight. The cause is in `status/uptime.py`: the window of the day bar runs from midnight to *one hour ago*, so for the first hour it ends before it starts, no probe fits, and the bar gets `None`, which `status/chart.py` draws as an empty slot. After 01:00 the window has data again, which is why the bar "fills itself". Nothing is lost: the probes are stored; only the bar ignores them.
## Details
- `day_window()` (`status/uptime.py:15-21`) returns `(midnight, now - 1 hour)`. The hour is left out on purpose: probes of the slowest region arrive late.
- `today_bar()` (`status/uptime.py:34-37`) keeps the probes with `start <= time <= end`. At 00:30 the end is 23:30 of the day before, so the list is empty and `uptime_percent([])` returns `None`.
- `bar_height(None)` (`status/chart.py:5-8`) is 0 pixels, so there is not even a stub bar.
- Reproduced with 30 probes of the first half hour after midnight: the window is 00:00 to 23:30 (previous day) and `today_bar` is `None`; at 01:30 the same probes give 100.0.
## What I would change (not done, you asked only for the reason)
1. End the window at `now` and mark the last hour as provisional in the page, or
2. keep the one-hour delay but never let the end go before the start: `end = max(start, now - timedelta(hours=1))`, and show "collecting data" instead of an empty slot when there are fewer than 30 probes.
Option 2 is the smaller change. A test for 00:30 belongs in `tests/test_uptime.py`.
## Not done
No code was changed. The late-probe delay itself was not measured; its size (one hour) comes from the comment in the code.
MD
  say "Report written. No files were changed."
  exit 0
fi

# ------------------------------------------------------------------------------------------
# Code steps
# ------------------------------------------------------------------------------------------
retry=0
has '^## The last check failed' && retry=1

run_tests() {
  tool "Bash python3 -m unittest discover -s tests -t ."
  TEST_OUT="$(python3 -m unittest discover -s tests -t . 2>&1 || true)"
  printf '%s\n' "$TEST_OUT" | tail -6 | shown
  TEST_SUMMARY="$(printf '%s\n' "$TEST_OUT" | grep -E '^(Ran|OK|FAILED)' | tr '\n' ' ')"
}

case "$topic" in
  freeship)
    say "I will start with how shipping is calculated."
    tool "Grep shipping_cents ."
    git grep -n 'shipping_cents' -- '*.py' | shown
    tool "Read storefront/pricing.py"
    say "Shipping is a flat 4.90 EUR for any cart that is not empty. The cart passes the subtotal after the coupon, so the limit will count the price the customer really pays for the goods."
    tool "Edit storefront/pricing.py"
    python3 - <<'PY'
p = "storefront/pricing.py"
s = open(p).read()
s = s.replace('SHIPPING_CENTS = 490\n', 'SHIPPING_CENTS = 490\nFREE_SHIPPING_FROM_CENTS = 5000\n')
s = s.replace('    if subtotal_cents <= 0:\n        return 0\n    return SHIPPING_CENTS', '    if subtotal_cents <= 0 or subtotal_cents >= FREE_SHIPPING_FROM_CENTS:\n        return 0\n    return SHIPPING_CENTS')
open(p, "w").write(s)
PY
    tool "Edit tests/test_pricing.py"
    python3 - <<'PY'
p = "tests/test_pricing.py"
s = open(p).read()
s = s.replace('''    def test_percent_coupon(self):''', '''    def test_free_shipping_from_the_limit(self):
        self.assertEqual(pricing.shipping_cents(5000), 0)
        self.assertEqual(pricing.shipping_cents(4999), pricing.SHIPPING_CENTS)

    def test_limit_counts_the_price_after_the_coupon(self):
        cart = Cart()
        cart.add("BAG-007")  # 59.00, with 10 percent off 53.10: free shipping
        self.assertEqual(cart.total_cents("WELCOME10"), 5900 - 590)
        cart.remove("BAG-007")
        cart.add("TEE-014", 2)  # 58.00, with 10 percent off 52.20: free as well
        self.assertEqual(cart.total_cents("WELCOME10"), 5800 - 580)

    def test_percent_coupon(self):''')
s = s.replace('''        cart.add("BAG-007")
        self.assertEqual(cart.total_cents("WELCOME10"), 5900 - 590 + pricing.SHIPPING_CENTS)''', '''        cart.add("TEE-014")
        self.assertEqual(cart.total_cents("WELCOME10"), 2900 - 290 + pricing.SHIPPING_CENTS)''')
open(p, "w").write(s)
PY
    tool "Edit CHANGELOG.md"
    sed -i 's/^- Nothing yet\./- Orders of 50.00 EUR or more (after a coupon) ship for free./' CHANGELOG.md
    say "The old coupon test used the tote bag, which now crosses the limit, so I moved it to the tee to keep it about the coupon only."
    run_tests
    cat >/farm/out/report.md <<MD
# Free shipping for orders of 50 EUR or more
## Summary
Orders with goods worth 50.00 EUR or more now ship for free. Below that, shipping stays 4.90 EUR. The limit is a named constant, \`FREE_SHIPPING_FROM_CENTS\`, in \`storefront/pricing.py\`.
## Decisions
- The limit is checked after the coupon, because that is the price the customer pays for the goods. A 59.00 EUR bag with a 10 percent coupon (53.10 EUR) ships for free; two tees at 58.00 EUR with the coupon (52.20 EUR) do too.
- An empty cart still ships nothing.
- The existing coupon test used the tote bag, which now crosses the limit. I moved it to the tee so it keeps testing only the coupon.
## Checks run
- \`python3 -m unittest discover -s tests -t .\`: ${TEST_SUMMARY}
## Not done
- The web layer still shows a fixed "Shipping 4.90 EUR" text on the cart page. It is not in this repository.
## Details
Changed \`storefront/pricing.py\` (the constant and the condition in \`shipping_cents\`), \`tests/test_pricing.py\` (two new tests, one moved), and \`CHANGELOG.md\`. Both sides of the limit are tested: 49.99 EUR pays shipping, 50.00 EUR does not.
MD
    ;;

  coupon)
   if has '^## The reviewer asked for changes'; then
    say "The reviewer found two gaps: the last valid day is not tested, and codes are compared exactly. I will fix both."
    tool "Read storefront/pricing.py"
    tool "Edit storefront/pricing.py"
    python3 - <<'PY'
p = "storefront/pricing.py"
s = open(p).read()
s = s.replace('    coupon = COUPONS.get(code)', '    code = code.strip().upper()\n    coupon = COUPONS.get(code)')
open(p, "w").write(s)
PY
    tool "Edit tests/test_api.py"
    python3 - <<'PY'
p = "tests/test_api.py"
s = open(p).read()
s = s.replace('''

if __name__''', '''
    def test_coupon_works_on_its_last_day(self):
        status, body = api.post_checkout({"items": [{"sku": "TEE-014"}], "coupon": "SPRING5"}, today=date(2025, 4, 30))
        self.assertEqual(status, 200)
        self.assertEqual(body["total_cents"], 2900 - 145 + 490)

    def test_code_is_trimmed_and_case_does_not_matter(self):
        status, body = api.post_checkout({"items": [{"sku": "TEE-014"}], "coupon": " welcome10 "}, today=date(2026, 1, 5))
        self.assertEqual(status, 200)
        self.assertEqual(body["total_cents"], 2900 - 290 + 490)


if __name__''', 1)
open(p, "w").write(s)
PY
    run_tests
    cat >/farm/out/report.md <<MD
# Unknown or expired coupons answer 422 instead of 500
## Summary
Checkout no longer crashes on a bad coupon. An unknown code answers 422 with "The code X is not valid."; an expired one answers 422 with "The code X expired on 2025-04-30.". Both carry \`"field": "coupon"\` so the shop can show the message next to the input. Codes are trimmed and compared without regard to case. Valid coupons work as before.
## Decisions
- A new \`CouponError\` (a \`ValueError\`) in \`storefront/pricing.py\` carries the customer-facing text; the API turns it into the 422.
- Expiry is compared with \`date.today()\`, and tests pass \`today\` in, so they do not depend on the day they run. A coupon works on its last day.
- After the review: a code is stripped and upper-cased before the lookup, so a copy and paste with a trailing space works.
- An expired code was silently accepted before. It is now refused.
## Checks run
- \`python3 -m unittest discover -s tests -t .\`: ${TEST_SUMMARY}
## Not done
- The web layer must show \`error\` for \`field: "coupon"\`. It is not in this repository.
## Details
Changed \`storefront/pricing.py\`, \`storefront/api.py\`, \`tests/test_api.py\` (five new tests: unknown, expired, valid, last day, trimmed and lower-case) and \`CHANGELOG.md\`.
MD
   else
    say "I will find where a coupon code is looked up."
    tool "Grep COUPONS|discount_cents ."
    git grep -n -E 'COUPONS|discount_cents' -- '*.py' | shown
    tool "Read storefront/pricing.py"
    tool "Read storefront/api.py"
    say "discount_cents() does COUPONS[code], so an unknown code raises KeyError, nobody catches it and the web layer answers 500. An expired code is not checked at all: SPRING5 still gives 5 percent."
    tool "Edit storefront/pricing.py"
    python3 - <<'PY'
p = "storefront/pricing.py"
s = open(p).read()
s = s.replace('''def shipping_cents''', '''class CouponError(ValueError):
    """The code cannot be used. The text is meant for the customer."""


def shipping_cents''', 1)
s = s.replace('''    coupon = COUPONS[code]
    return''', '''    coupon = COUPONS.get(code)
    if coupon is None:
        raise CouponError("The code %s is not valid." % code)
    if (today or date.today()) > coupon["expires"]:
        raise CouponError("The code %s expired on %s." % (code, coupon["expires"].isoformat()))
    return''')
open(p, "w").write(s)
PY
    tool "Edit storefront/api.py"
    python3 - <<'PY'
p = "storefront/api.py"
s = open(p).read()
s = s.replace('from . import catalog\n', 'from . import catalog\nfrom .pricing import CouponError\n')
s = s.replace('''    total = cart.total_cents(body.get("coupon"), today)
''', '''    try:
        total = cart.total_cents(body.get("coupon"), today)
    except CouponError as err:
        return 422, {"error": str(err), "field": "coupon"}
''')
open(p, "w").write(s)
PY
    tool "Edit tests/test_api.py"
    python3 - <<'PY'
p = "tests/test_api.py"
s = open(p).read()
s = s.replace('from storefront import api\n', 'from datetime import date\n\nfrom storefront import api\n')
s = s.replace('''

if __name__''', '''
    def test_unknown_coupon_is_a_422_not_a_crash(self):
        status, body = api.post_checkout({"items": [{"sku": "TEE-014"}], "coupon": "NOPE"})
        self.assertEqual(status, 422)
        self.assertEqual(body["field"], "coupon")
        self.assertIn("not valid", body["error"])

    def test_expired_coupon_names_the_day(self):
        status, body = api.post_checkout({"items": [{"sku": "TEE-014"}], "coupon": "SPRING5"}, today=date(2026, 1, 5))
        self.assertEqual(status, 422)
        self.assertIn("expired on 2025-04-30", body["error"])

    def test_valid_coupon_still_works(self):
        status, body = api.post_checkout({"items": [{"sku": "TEE-014"}], "coupon": "WELCOME10"}, today=date(2026, 1, 5))
        self.assertEqual(status, 200)
        self.assertEqual(body["total_cents"], 2900 - 290 + 490)


if __name__''', 1)
open(p, "w").write(s)
PY
    tool "Edit CHANGELOG.md"
    sed -i 's/^- Nothing yet\./- Checkout answers 422 with a readable message for an unknown or expired coupon, instead of a 500./' CHANGELOG.md
    run_tests
    cat >/farm/out/report.md <<MD
# Unknown or expired coupons answer 422 instead of 500
## Summary
Checkout no longer crashes on a bad coupon. An unknown code answers 422 with "The code X is not valid."; an expired one answers 422 with "The code X expired on 2025-04-30.". Both carry \`"field": "coupon"\` so the shop can show the message next to the input. Valid coupons work as before.
## Decisions
- A new \`CouponError\` (a \`ValueError\`) in \`storefront/pricing.py\` carries the customer-facing text; the API turns it into the 422.
- Expiry is compared with \`date.today()\`, and tests pass \`today\` in, so they do not depend on the day they run.
- An expired code was silently accepted before. It is now refused; the customer who still has it gets a message instead of a discount.
## Checks run
- \`python3 -m unittest discover -s tests -t .\`: ${TEST_SUMMARY}
## Not done
- The web layer must show \`error\` for \`field: "coupon"\`. It is not in this repository.
## Details
Changed \`storefront/pricing.py\`, \`storefront/api.py\`, \`tests/test_api.py\` (three new tests: unknown, expired, valid) and \`CHANGELOG.md\`.
MD
   fi
    ;;

  cache)
    say "Product search is slow at peak and the same queries repeat, so a small cache in front of the catalogue should help. First I want to see who calls search()."
    tool "Grep search ."
    git grep -n 'search' -- '*.py' | shown
    tool "Read storefront/catalog.py"
    tool "Read storefront/api.py"
    say "search() scans the whole list for every call. The catalogue is an in-memory list today, but the real one will sit in the database, so the cache goes around search(), not inside the list scan."
    say "Plan: a TTLCache in storefront/cache.py with an injectable clock (tests must not sleep), 60 seconds, keyed by the normalised query, bounded to 500 entries."
    tool "Write storefront/cache.py"
    cat >storefront/cache.py <<'PY'
"""A small in-memory cache whose entries expire."""
import time
from collections import OrderedDict


class TTLCache:
    def __init__(self, ttl_seconds=60, max_entries=500, clock=time.monotonic):
        self.ttl = ttl_seconds
        self.max_entries = max_entries
        self._clock = clock
        self._items = OrderedDict()  # key -> (expires_at, value)

    def get(self, key, compute):
        now = self._clock()
        hit = self._items.get(key)
        if hit is not None and hit[0] > now:
            self._items.move_to_end(key)
            return hit[1]
        value = compute()
        self._items[key] = (now + self.ttl, value)
        self._items.move_to_end(key)
        while len(self._items) > self.max_entries:
            self._items.popitem(last=False)  # the one not used for the longest time
        return value
PY
    tool "Write tests/test_cache.py"
    cat >tests/test_cache.py <<'PY'
import unittest

from storefront.cache import TTLCache


class Clock:
    def __init__(self):
        self.now = 0.0

    def __call__(self):
        return self.now


class TTLCacheTest(unittest.TestCase):
    def setUp(self):
        self.clock = Clock()
        self.calls = 0
        self.cache = TTLCache(ttl_seconds=60, max_entries=2, clock=self.clock)

    def compute(self):
        self.calls += 1
        return self.calls

    def test_second_call_inside_the_ttl_is_a_hit(self):
        self.assertEqual(self.cache.get("mug", self.compute), 1)
        self.clock.now = 59
        self.assertEqual(self.cache.get("mug", self.compute), 1)
        self.assertEqual(self.calls, 1)

    def test_entry_expires_after_the_ttl(self):
        self.cache.get("mug", self.compute)
        self.clock.now = 60
        self.assertEqual(self.cache.get("mug", self.compute), 2)

    def test_the_least_recently_used_entry_goes_first(self):
        self.cache.get("a", self.compute)
        self.cache.get("b", self.compute)
        self.cache.get("a", self.compute)  # a is fresh again
        self.cache.get("c", self.compute)  # b is dropped
        self.calls = 10
        self.cache.get("b", self.compute)
        self.assertEqual(self.calls, 11)


if __name__ == "__main__":
    unittest.main()
PY
    tool "Bash python3 -m unittest tests.test_cache -v"
    python3 -m unittest tests.test_cache -v 2>&1 | shown
    say "The cache works on its own. Now the part that is easy to get wrong: the key must be the normalised query, otherwise 'Mug' and 'mug ' are two entries."
    tool "Edit storefront/api.py"
    python3 - <<'PY'
p = "storefront/api.py"
s = open(p).read()
s = s.replace('from . import catalog\n', 'from . import catalog\nfrom .cache import TTLCache\n')
s = s.replace('def get_products(query=""):\n    found = catalog.search(query) if query else catalog.PRODUCTS', 'SEARCH_CACHE = TTLCache(ttl_seconds=60, max_entries=500)\n\n\ndef get_products(query=""):\n    key = query.strip().lower()\n    found = SEARCH_CACHE.get(key, lambda: catalog.search(key)) if key else catalog.PRODUCTS')
open(p, "w").write(s)
PY
    tool "Bash python3 -m unittest discover -s tests -t ."
    python3 -m unittest discover -s tests -t . 2>&1 | tail -4 | shown
    say "Green. Before I call it done I want a number, not a feeling: the same 20 queries, 50 000 requests, with and without the cache."
    tool "Bash python3 (benchmark: 50 000 searches over 20 distinct queries)"
    python3 - <<'PY' | shown
import time
from storefront import api, catalog
from storefront.cache import TTLCache
queries = ["mug", "tee", "bag", "lamp", "notebook", "MUG-001", "cotton", "brass", "canvas", "dot",
           "camp", "organic", "desk", "tote", "grid", "enamel", "waxed", "TEE-014", "LMP", "NTB"]
N = 50000
t = time.perf_counter()
for i in range(N):
    catalog.search(queries[i % 20])
plain = time.perf_counter() - t
api.SEARCH_CACHE = TTLCache(ttl_seconds=60)
t = time.perf_counter()
for i in range(N):
    api.get_products(queries[i % 20])
cached = time.perf_counter() - t
print("without cache: %.0f ms for %d searches" % (plain * 1000, N))
print("with cache:    %.0f ms for %d searches" % (cached * 1000, N))
PY
    say "With five products in a list the cache is not faster, as I expected: the scan costs nothing. It pays when search() goes to the database, so I will measure that with the database before I claim a speed-up. First the full run once more."
    tool "Bash python3 -m unittest discover -s tests -t . -v"
    sleep 14400
    ;;

  renumber)
    say "I will look at how the next invoice number is built."
    tool "Read invoices/numbering.py"
    tool "Read tests/test_numbering.py"
    if [ "$retry" = 0 ]; then
      say "The count is taken from the last number and the year only replaces the year part. To restart in January the count has to be reset when the year changes."
      tool "Edit invoices/numbering.py"
      python3 - <<'PY'
p = "invoices/numbering.py"
s = open(p).read()
s = s.replace('"""The number after `last`. The count keeps running across years."""', '"""The number after `last`. The count starts again at 0001 in a new year."""')
s = s.replace('''    return "INV-%d-%04d" % (year, int(match.group(2)) + 1)''', '''    last_year, count = int(match.group(1)), int(match.group(2))
    if year != last_year:
        count = 0
    return "INV-%d-%04d" % (year, count + 1)''')
open(p, "w").write(s)
PY
      say "I changed the rule in one place. Running the tests."
    else
      say "The last check failed: the old test still expects the count to run on across years. I will keep the old count when the caller does not say otherwise, by passing the policy in."
      tool "Edit invoices/numbering.py"
      python3 - <<'PY'
p = "invoices/numbering.py"
s = open(p).read()
s = s.replace("def next_number(last, year):", "def next_number(last, year, restart_yearly):")
s = s.replace("    if year != last_year:\n        count = 0", "    if restart_yearly and year != last_year:\n        count = 0")
open(p, "w").write(s)
PY
    fi
    run_tests
    say "Tests do not pass yet."
    ;;

  vat)
    say "I will find where VAT is added up."
    tool "Grep vat_cents ."
    git grep -n 'vat_cents' -- '*.py' | shown
    tool "Read invoices/models.py"
    say "Invoice.vat_cents() sums the net amounts per rate and rounds once per rate. The accountant wants the VAT of every line rounded to the cent first, as it is printed on the invoice, and then summed. The two differ by a cent here and there."
    tool "Edit invoices/models.py"
    python3 - <<'PY'
p = "invoices/models.py"
s = open(p).read()
s = s.replace('''        # VAT is worked out on the invoice total per rate, as the tax office asks
        by_rate = {}
        for line in self.lines:
            by_rate[line.vat_percent] = by_rate.get(line.vat_percent, 0) + line.net_cents()
        return sum(tax.vat_cents(net, rate) for rate, net in by_rate.items())''', '''        # VAT is rounded on every line, then summed: the invoice total equals the sum of the printed lines
        return sum(tax.vat_cents(line.net_cents(), line.vat_percent) for line in self.lines)''')
open(p, "w").write(s)
PY
    tool "Edit tests/test_models.py"
    python3 - <<'PY'
p = "tests/test_models.py"
s = open(p).read()
s = s.replace('''

if __name__''', '''
    def test_vat_is_rounded_per_line(self):
        # 10.50 EUR at 19 percent is 1.995 EUR: 2.00 EUR on each line, 6.00 EUR together.
        # Rounded on the total it would be 5.99 EUR, one cent less than the printed lines.
        inv = Invoice("INV-2025-0003", "Harbor Cafe", [Line("Sticker pack", 1, 1050)] * 3)
        self.assertEqual(inv.vat_cents(), 600)
        self.assertEqual(inv.gross_cents(), 3150 + 600)


if __name__''', 1)
open(p, "w").write(s)
PY
    tool "Edit CHANGELOG.md"
    [ -f CHANGELOG.md ] || printf '# Changelog\n\n## Unreleased\n- VAT is rounded on every line and then summed, so the total matches the printed lines.\n' >CHANGELOG.md
    run_tests
    cat >/farm/out/report.md <<MD
# VAT is rounded per line, then summed
## Summary
\`Invoice.vat_cents()\` now rounds the VAT of every line to the cent and adds the results. Before, it added the net amounts per rate and rounded once, which could differ from the printed lines by a cent.
## Decisions
- Rounding stays "half up" (\`tax.vat_cents\`), only the place where it happens moved.
- The two existing tests keep their numbers: their lines happen to round the same way both ways.
- Invoices that were already sent are not recalculated.
## Checks run
- \`python3 -m unittest discover -s tests -t .\`: ${TEST_SUMMARY}
## Not done
- Stored invoices are not recalculated; a totals difference of one cent can show up if someone re-renders an old invoice.
## Details
Changed \`invoices/models.py\`, \`tests/test_models.py\` (one new test with three lines of 10.50 EUR: 6.00 EUR per line against 5.99 EUR on the total) and added \`CHANGELOG.md\`.
MD
    ;;

  *)
    say "I do not know this task."
    exit 1
    ;;
esac
say "Done."
