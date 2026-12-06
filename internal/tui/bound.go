package tui

import (
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// listBound is what a capped read knows about the rows it did not fetch (D8).
//
// Every list here is read with a cap -- fifty issues, fifty pull requests, a
// hundred repositories, two hundred board cards -- and the counts used to be
// the rows that came back: a tab said "(50)" as though fifty were all there
// were. The cap was drawn as the total, which is the one thing a count must
// never be.
type listBound struct {
	// total is the server's own count of the whole list, -1 when it gave none.
	total int
	// more is the read stopping at its cap while more may exist: the adapter
	// said so, or -- with no total to go on -- the answer came back full.
	more bool
	// olderMissing says which end of an issue's comments was not read: the
	// older (Issues.Comments keeps the newest), or the newer (the one-request
	// read's embedded page holds the oldest). It means nothing elsewhere.
	olderMissing bool
	// note is a pull request's threads' forge.Bound.CutNote: which threads
	// the walk left unread, in the words the CLI uses.
	note string
}

// searchBound is the bound of a read capped at limit that returned n rows and
// the server's total (-1 for none).
func searchBound(n, limit, total int) *listBound {
	return &listBound{total: total, more: limit > 0 && n >= limit}
}

// capBound is searchBound for a read whose server gives no total.
func capBound(n, limit int) *listBound { return searchBound(n, limit, -1) }

// pagerBound is a code host's word on where its walk stopped.
func pagerBound(b forge.Bound, limit int) *listBound {
	return &listBound{total: -1, more: b.Truncated, note: b.CutNote(limit)}
}

// countText is how many things a list holds, never a cap drawn as the total:
// "50 of 312" where the server counted more than came back, "50+" where it
// said only that more exist (or came back full and said nothing), else "50".
func countText(n int, b *listBound) string {
	switch {
	case b == nil:
	case b.total > n:
		return fmt.Sprintf("%d of %d", n, b.total)
	case b.total < 0 && b.more:
		return fmt.Sprintf("%d+", n)
	}
	return fmt.Sprintf("%d", n)
}

// unloaded is how many of a list's things a read left out, when the server
// counted them, and 0 when it did not or left none.
func (b *listBound) unloaded(n int) int {
	if b == nil || b.total <= n {
		return 0
	}
	return b.total - n
}

// capNote is a row that says what a capped read did not fetch, where those
// rows would have been. Its detail says the same at length.
type capNote struct{ text string }

func (n capNote) detail() detail {
	return detail{Title: "not loaded", Text: n.text}
}
