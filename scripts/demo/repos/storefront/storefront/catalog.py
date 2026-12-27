"""Product catalogue. An in-memory list stands in for the database."""
from dataclasses import dataclass


@dataclass(frozen=True)
class Product:
    sku: str
    name: str
    price_cents: int
    stock: int = 0


PRODUCTS = [
    Product("MUG-001", "Enamel camp mug", 1450, 120),
    Product("TEE-014", "Organic cotton tee", 2900, 64),
    Product("BAG-007", "Waxed canvas tote", 5900, 18),
    Product("LMP-210", "Brass desk lamp", 8900, 7),
    Product("NTB-003", "Dot-grid notebook", 850, 300),
]


def find(sku):
    for product in PRODUCTS:
        if product.sku == sku:
            return product
    return None


def search(query):
    """Products whose name or SKU contains the query, ignoring case."""
    needle = query.strip().lower()
    return [p for p in PRODUCTS if needle in p.name.lower() or needle in p.sku.lower()]
