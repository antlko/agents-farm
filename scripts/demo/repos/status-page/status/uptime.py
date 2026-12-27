"""Uptime per day from probe results.

A probe result is (timestamp, ok). Probes run every minute from three regions.
"""
from datetime import datetime, timedelta


def uptime_percent(results):
    """Share of successful probes, or None when there were no probes."""
    if not results:
        return None
    return round(100.0 * sum(1 for _, ok in results if ok) / len(results), 2)


def day_window(now):
    """The window the chart shows for 'today': from midnight until an hour ago.

    The last hour is left out because probes of the slowest region arrive late.
    """
    start = now.replace(hour=0, minute=0, second=0, microsecond=0)
    return start, now - timedelta(hours=1)


def daily_bars(results, now, days=30):
    """One (date, percent) pair per day, newest last. A day with no data is None."""
    bars = []
    for back in range(days - 1, -1, -1):
        day = (now - timedelta(days=back)).date()
        in_day = [r for r in results if r[0].date() == day]
        bars.append((day, uptime_percent(in_day)))
    return bars


def today_bar(results, now):
    start, end = day_window(now)
    window = [r for r in results if start <= r[0] <= end]
    return uptime_percent(window)
