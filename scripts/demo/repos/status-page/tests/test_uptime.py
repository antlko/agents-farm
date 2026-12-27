import unittest
from datetime import datetime

from status import uptime


class UptimeTest(unittest.TestCase):
    def test_no_probes_is_none(self):
        self.assertIsNone(uptime.uptime_percent([]))

    def test_share_of_ok(self):
        results = [(datetime(2026, 3, 1, 10, m), m != 3) for m in range(10)]
        self.assertEqual(uptime.uptime_percent(results), 90.0)

    def test_daily_bars_cover_the_days(self):
        now = datetime(2026, 3, 10, 12, 0)
        bars = uptime.daily_bars([(datetime(2026, 3, 10, 9, 0), True)], now, days=3)
        self.assertEqual([b[1] for b in bars], [None, None, 100.0])


if __name__ == "__main__":
    unittest.main()
