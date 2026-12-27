"""An invoice and its lines."""
from dataclasses import dataclass, field

from . import tax


@dataclass
class Line:
    description: str
    qty: int
    unit_net_cents: int
    vat_percent: int = 19

    def net_cents(self):
        return self.qty * self.unit_net_cents


@dataclass
class Invoice:
    number: str
    customer: str
    lines: list = field(default_factory=list)

    def net_cents(self):
        return sum(line.net_cents() for line in self.lines)

    def vat_cents(self):
        # VAT is worked out on the invoice total per rate, as the tax office asks
        by_rate = {}
        for line in self.lines:
            by_rate[line.vat_percent] = by_rate.get(line.vat_percent, 0) + line.net_cents()
        return sum(tax.vat_cents(net, rate) for rate, net in by_rate.items())

    def gross_cents(self):
        return self.net_cents() + self.vat_cents()
