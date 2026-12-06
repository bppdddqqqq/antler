package wiki

import "testing"

func TestCanReportsOnlyDeclaredFeatures(t *testing.T) {
	c := Capabilities{Features: []string{FeatureStructuredQuery}}
	if !c.Can(FeatureStructuredQuery) {
		t.Error("a declared feature is reported as absent")
	}
	if c.Can("no-such-feature") {
		t.Error("an undeclared feature is reported as present")
	}
	if (Capabilities{}).Can(FeatureStructuredQuery) {
		t.Error("an adapter declaring nothing must report nothing")
	}
}

// A ref built from --title must not be mistaken for one built from an id: the
// adapter sends a different request for each, and guessing wrong is a lookup
// against the wrong endpoint.
func TestByIDDistinguishesTheTwoWaysAPageIsAddressed(t *testing.T) {
	if !(PageRef{ID: "12345"}).ByID() {
		t.Error("a ref with an id must report ByID")
	}
	if (PageRef{Title: "Release Notes"}).ByID() {
		t.Error("a ref with only a title must not report ByID")
	}
	if (PageRef{Title: "Release Notes", Space: "OPS"}).ByID() {
		t.Error("a space does not make a title lookup an id lookup")
	}
}
