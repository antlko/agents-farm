"""VAT. Rates are percents, amounts are integer cents."""


def vat_cents(net_cents, rate_percent):
    """VAT on an amount, rounded half up to the cent."""
    return (net_cents * rate_percent * 2 + 100) // 200


def gross_cents(net_cents, rate_percent):
    return net_cents + vat_cents(net_cents, rate_percent)
