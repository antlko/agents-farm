import unittest

from storefront import pricing
from storefront.cart import Cart


class PricingTest(unittest.TestCase):
    def test_empty_cart_ships_nothing(self):
        self.assertEqual(pricing.shipping_cents(0), 0)

    def test_small_order_pays_shipping(self):
        self.assertEqual(pricing.shipping_cents(2900), pricing.SHIPPING_CENTS)

    def test_percent_coupon(self):
        self.assertEqual(pricing.discount_cents(10000, "WELCOME10"), 1000)

    def test_total_with_coupon(self):
        cart = Cart()
        cart.add("BAG-007")
        self.assertEqual(cart.total_cents("WELCOME10"), 5900 - 590 + pricing.SHIPPING_CENTS)


if __name__ == "__main__":
    unittest.main()
