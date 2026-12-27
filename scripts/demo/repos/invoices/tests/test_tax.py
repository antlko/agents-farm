import unittest

from invoices import tax


class TaxTest(unittest.TestCase):
    def test_rounds_half_up(self):
        self.assertEqual(tax.vat_cents(1050, 19), 200)   # 199.5 -> 200
        self.assertEqual(tax.vat_cents(1049, 19), 199)   # 199.31 -> 199

    def test_gross(self):
        self.assertEqual(tax.gross_cents(10000, 19), 11900)


if __name__ == "__main__":
    unittest.main()
