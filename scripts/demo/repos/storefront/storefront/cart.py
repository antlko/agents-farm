"""The shopping cart of one visitor."""
from . import catalog, pricing


class Cart:
    def __init__(self):
        self._lines = {}

    def add(self, sku, qty=1):
        product = catalog.find(sku)
        if product is None:
            raise ValueError("unknown product " + sku)
        wanted = self._lines.get(sku, 0) + qty
        if wanted > product.stock:
            raise ValueError("only %d of %s in stock" % (product.stock, sku))
        self._lines[sku] = wanted

    def remove(self, sku):
        self._lines.pop(sku, None)

    def subtotal_cents(self):
        return sum(catalog.find(sku).price_cents * qty for sku, qty in self._lines.items())

    def total_cents(self, coupon=None, today=None):
        subtotal = self.subtotal_cents()
        discount = pricing.discount_cents(subtotal, coupon, today) if coupon else 0
        return subtotal - discount + pricing.shipping_cents(subtotal - discount)
