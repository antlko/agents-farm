import unittest

from storefront import api


class ApiTest(unittest.TestCase):
    def test_search_finds_the_mug(self):
        status, body = api.get_products("mug")
        self.assertEqual(status, 200)
        self.assertEqual([p["sku"] for p in body["products"]], ["MUG-001"])

    def test_checkout_unknown_product_is_a_400(self):
        status, body = api.post_checkout({"items": [{"sku": "NOPE-1"}]})
        self.assertEqual(status, 400)
        self.assertIn("unknown product", body["error"])

    def test_checkout_total(self):
        status, body = api.post_checkout({"items": [{"sku": "TEE-014"}]})
        self.assertEqual(status, 200)
        self.assertEqual(body["total_cents"], 2900 + 490)


if __name__ == "__main__":
    unittest.main()
