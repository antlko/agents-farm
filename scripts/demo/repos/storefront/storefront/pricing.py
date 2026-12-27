"""Shipping and coupons. All amounts are integer cents."""
from datetime import date

SHIPPING_CENTS = 490

COUPONS = {
    "WELCOME10": {"percent": 10, "expires": date(2099, 12, 31)},
    "SPRING5": {"percent": 5, "expires": date(2025, 4, 30)},
}


def shipping_cents(subtotal_cents):
    if subtotal_cents <= 0:
        return 0
    return SHIPPING_CENTS


def discount_cents(subtotal_cents, code, today=None):
    coupon = COUPONS[code]
    return subtotal_cents * coupon["percent"] // 100
