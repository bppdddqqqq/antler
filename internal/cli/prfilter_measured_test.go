package cli

import (
	"encoding/json"
	"os"
	"testing"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// prfilterRecord is the part of tests/fixtures/prfilter/cases.json this test
// reads: per host, which feature each measured case stands behind.
type prfilterRecord struct {
	Hosts map[string]struct {
		Cases []struct {
			Feature        string `json:"feature"`
			Verdict        string `json:"verdict"`
			Discriminating bool   `json:"discriminating"`
		} `json:"cases"`
	} `json:"hosts"`
}

// measuredOn names which host's measurement stands behind each code contract.
// A code contract missing here fails the test below rather than passing it by
// not looking: a new adapter has to say where its filters were measured, or
// that it declares none.
var measuredOn = map[string]string{
	"bitbucket-dc-10": "bitbucket-dc",
	"gitlab-saas-v4":  "gitlab",
	"github-saas-v3":  "github",
}

// A "who" filter is DECLARED only where it was MEASURED.
//
// The standing rule is that a server-side filter is measured against a real
// server before an adapter trusts it, because a server that does not know a
// parameter answers 200 with the unfiltered list -- and every host #150
// measured does exactly that. TestEveryCodeAdapterDecidesAboutTheReviewerFilter
// holds a declaration to the adapter's own behaviour; this holds it to the
// measurement, which is the half no request assertion can check.
//
// A "mine" feature may rest on its by-login sibling: it sends the same
// parameter filled from the adapter's own Me(), and the credential under test
// may review or have written nothing, which makes its own case honest but not
// discriminating. And an adapter declaring both an author and a reviewer
// filter is sent both at once by `pr list --mine --reviewer X`, so the
// combination has to have been measured too -- ANDed is not the only thing a
// server could do with two.
func TestEveryDeclaredWhoFilterWasMeasuredOnItsHost(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/prfilter/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec prfilterRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("tests/fixtures/prfilter/cases.json: %v", err)
	}
	restsOn := map[string]string{
		forge.FeatureReviewerMine: forge.FeatureReviewerByLogin,
		forge.FeatureAuthorMine:   "author-by-login",
	}
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Code == nil {
			continue
		}
		checked++
		t.Run(c.ID, func(t *testing.T) {
			host, ok := measuredOn[c.ID]
			if !ok {
				t.Fatalf("%s has a code adapter and no entry in measuredOn: name the host its filters were measured on", c.ID)
			}
			honoured := map[string]bool{} // feature -> a discriminating HONOURED case exists
			for _, cs := range rec.Hosts[host].Cases {
				if cs.Feature != "" && cs.Verdict == "HONOURED" && cs.Discriminating {
					honoured[cs.Feature] = true
				}
			}
			has := func(f string) bool {
				for _, cs := range rec.Hosts[host].Cases {
					if cs.Feature == f && cs.Verdict == "HONOURED" {
						return true
					}
				}
				return false
			}
			caps := c.Code(pkgclient.Deps{
				Source:   config.Source{Name: "src", Kind: c.Kind, Host: "code.example.invalid"},
				Contract: c,
			}).Capabilities()
			for _, f := range []string{forge.FeatureReviewerByLogin, forge.FeatureReviewerMine, forge.FeatureAuthorMine} {
				if !caps.Can(f) {
					continue
				}
				switch {
				case honoured[f]:
				case has(f) && honoured[restsOn[f]]:
				default:
					t.Errorf("%s declares %q, and %s's record in tests/fixtures/prfilter/cases.json carries no "+
						"honoured, discriminating measurement of it -- measure it on a real server first", c.ID, f, host)
				}
			}
			author := caps.Can(forge.FeatureAuthorMine)
			reviewer := caps.Can(forge.FeatureReviewerByLogin) || caps.Can(forge.FeatureReviewerMine)
			if author && reviewer && !honoured["author-and-reviewer"] {
				t.Errorf("%s declares an author and a reviewer filter, which pr list --mine --reviewer sends together, "+
					"and %s's record carries no honoured, discriminating measurement of the two at once", c.ID, host)
			}
		})
	}
	if checked < 3 {
		t.Fatalf("only %d code contracts were checked; the table has more than that", checked)
	}
}
