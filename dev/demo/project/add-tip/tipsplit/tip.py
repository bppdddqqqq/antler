def with_tip(total_cents: int, percent: int) -> int:
    """The bill with a tip of `percent` per cent added."""
    return int(total_cents * (100 + percent) / 100)
