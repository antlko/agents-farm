import unittest

from storefront.cart import Cart


class CartTest(unittest.TestCase):
    def test_subtotal_adds_up_lines(self):
        cart = Cart()
        cart.add("MUG-001", 2)
        cart.add("NTB-003")
        self.assertEqual(cart.subtotal_cents(), 2 * 1450 + 850)

    def test_cannot_add_more_than_in_stock(self):
        cart = Cart()
        with self.assertRaises(ValueError):
            cart.add("LMP-210", 8)

    def test_remove_forgets_the_line(self):
        cart = Cart()
        cart.add("TEE-014")
        cart.remove("TEE-014")
        self.assertEqual(cart.subtotal_cents(), 0)


if __name__ == "__main__":
    unittest.main()
