def split(total_cents: int, people: int) -> list[int]:
    """Split a bill into one share per person; the shares add up to the total."""
    if people < 1:
        raise ValueError("need at least one person")
    share, leftover = divmod(total_cents, people)
    return [share + 1 if i < leftover else share for i in range(people)]
