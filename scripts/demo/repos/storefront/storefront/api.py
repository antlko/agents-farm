"""Handlers the web layer calls. Each returns (status code, JSON-able body)."""
from . import catalog
from .cart import Cart


def get_products(query=""):
    found = catalog.search(query) if query else catalog.PRODUCTS
    return 200, {"products": [{"sku": p.sku, "name": p.name, "price_cents": p.price_cents} for p in found]}


def post_checkout(body, today=None):
    cart = Cart()
    for item in body.get("items", []):
        try:
            cart.add(item["sku"], item.get("qty", 1))
        except ValueError as err:
            return 400, {"error": str(err)}
    total = cart.total_cents(body.get("coupon"), today)
    return 200, {"total_cents": total}
