"""Invoice numbers look like INV-2025-0042: the year and a running count."""
import re

PATTERN = re.compile(r"^INV-(\d{4})-(\d{4})$")


def next_number(last, year):
    """The number after `last`. The count keeps running across years."""
    if last is None:
        return "INV-%d-0001" % year
    match = PATTERN.match(last)
    if match is None:
        raise ValueError("not an invoice number: " + last)
    return "INV-%d-%04d" % (year, int(match.group(2)) + 1)
