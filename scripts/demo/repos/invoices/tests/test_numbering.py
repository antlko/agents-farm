import unittest

from invoices.numbering import next_number


class NumberingTest(unittest.TestCase):
    def test_first_invoice(self):
        self.assertEqual(next_number(None, 2025), "INV-2025-0001")

    def test_count_goes_on(self):
        self.assertEqual(next_number("INV-2025-0042", 2025), "INV-2025-0043")

    def test_count_goes_on_across_years(self):
        self.assertEqual(next_number("INV-2025-0310", 2026), "INV-2026-0311")

    def test_rejects_garbage(self):
        with self.assertRaises(ValueError):
            next_number("2025/42", 2025)


if __name__ == "__main__":
    unittest.main()
