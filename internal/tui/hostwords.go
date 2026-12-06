package tui

import (
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// The code host's own words, and the keys it cannot honour (G-P5).
//
// Both are asked of the adapter -- forge.Vocabulary by type assertion, the
// verdicts and features on forge.Capabilities -- and never answered by
// comparing a host's name: this package cannot tell a Bitbucket source from
// a GitLab one (amendment A1), and a list of names kept here would be a
// second answer to "which host is this" that the next adapter is not in.

// fallbackWords is this package's own vocabulary, for a host that says none.
var fallbackWords = forge.Words{Product: "the code host", Decline: "decline", PR: "PR"}

// hostWords is what the code host calls itself and a decline, word by word,
// with this package's own words for any it does not say.
func hostWords(code forge.Code) forge.Words {
	w := fallbackWords
	v, ok := code.(forge.Vocabulary)
	if !ok {
		return w
	}
	got := v.Words()
	if got.Product != "" {
		w.Product = got.Product
	}
	if got.Decline != "" {
		w.Decline = got.Decline
	}
	if got.PR != "" {
		w.PR = got.PR
	}
	return w
}

// fallbackWikiWord is this package's own name for a wiki that says none.
const fallbackWikiWord = "the wiki"

// wikiWord is what the wiki calls itself -- "Confluence", "GitLab wiki" --
// by wiki.Vocabulary, the rule hostWords keeps for the code host: `3` read
// "Confluence" on a GitLab workspace, where it is the project's own wiki.
func wikiWord(w wiki.Wiki) string {
	if v, ok := w.(wiki.Vocabulary); ok {
		if p := v.Words().Product; p != "" {
			return p
		}
	}
	return fallbackWikiWord
}

// hostCannot is why the code host cannot carry out the write action names,
// in one line naming the host and the key, or "" when it can -- and when
// there is no code host to ask, since a key with nothing behind it is
// refused elsewhere, in words about that.
//
// Asked BEFORE anything else happens: GitHub's adapter refused a withdrawn
// review and a draft marked ready, and GitLab's a needs-work, only once the
// modal had opened and a preview been asked for -- the confirmation ceremony
// performed for an act the adapter knew it would not do, which is the very
// thing forge.Capabilities exists to stop (`antler pr needs-work` asks it
// first for the same reason).
func hostCannot(code forge.Code, action string) string {
	if code == nil {
		return ""
	}
	caps := code.Capabilities()
	var what, key string
	switch action {
	case "unapprove":
		if caps.Records("unapproved") {
			return ""
		}
		what, key = "withdraw a review", "u"
	case "needs-work":
		if caps.Records("needs-work") {
			return ""
		}
		what, key = "record a needs-work verdict", "X"
	case "publish":
		if caps.Can(forge.FeatureDraftEdit) {
			return ""
		}
		what, key = "mark a draft ready from here", "W"
	default:
		return ""
	}
	return fmt.Sprintf("%s cannot %s, so %s is not offered here", hostWords(code).Product, what, key)
}
