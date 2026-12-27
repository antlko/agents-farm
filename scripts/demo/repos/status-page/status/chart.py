"""Turns bars into what the web page draws."""


def bar_height(percent):
    """Height in pixels of one bar. No data is drawn as an empty slot."""
    if percent is None:
        return 0
    return max(2, int(percent * 0.6))
