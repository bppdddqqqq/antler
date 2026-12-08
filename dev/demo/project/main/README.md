# tipsplit

A tiny library for splitting a restaurant bill between friends.

It works in whole cents, so no share is ever off by a fraction of a cent.
`split(total_cents, people)` returns one share per person and the shares always add up to the total.
