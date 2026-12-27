import unittest

from invoices.models import Invoice, Line


class InvoiceTest(unittest.TestCase):
    def test_totals(self):
        inv = Invoice("INV-2025-0001", "Harbor Cafe", [Line("Setup", 1, 12000), Line("Support", 3, 4500)])
        self.assertEqual(inv.net_cents(), 25500)
        self.assertEqual(inv.vat_cents(), 4845)
        self.assertEqual(inv.gross_cents(), 30345)

    def test_two_rates(self):
        inv = Invoice("INV-2025-0002", "Harbor Cafe", [Line("Hosting", 1, 10000, 19), Line("Books", 1, 4000, 7)])
        self.assertEqual(inv.vat_cents(), 1900 + 280)


if __name__ == "__main__":
    unittest.main()
