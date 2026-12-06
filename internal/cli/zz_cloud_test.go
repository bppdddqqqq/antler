package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// TestZZCloudReads is a probe run by hand against a live Atlassian Cloud
// organisation, never by the suite: LIVE names the organisation to resolve,
// and its issues and wiki roles are the sources asked.
func TestZZCloudReads(t *testing.T) {
	org := os.Getenv("LIVE")
	if org == "" {
		t.Skip("")
	}
	t.Setenv("ANTLER_PROJECT", "")
	cfg, err := config.Assemble(config.ResolveInput{For: org, SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	src, ok := cfg.Resolution.Roles[config.RoleIssues]
	if !ok {
		t.Fatalf("%s fills no issues role", org)
	}
	c, err := newClient(src.Target(), secret.Open())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	show := func(label, path string) map[string]any {
		var m map[string]any
		if _, _, err := c.JSONRaw(ctx, path, nil, &m); err != nil {
			fmt.Printf("%-42s ERR %v\n", label, err)
			return nil
		}
		ks := make([]string, 0, len(m))
		for k := range m {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		fmt.Printf("%-42s ok  keys=%v\n", label, ks)
		return m
	}

	fmt.Println("=== ROW: what does /myself return on Cloud? ===")
	me := show("GET /rest/api/2/myself", "/rest/api/2/myself")
	if me != nil {
		fmt.Printf("   name=%v  accountId=%v  displayName=%v  emailAddress=%v\n",
			me["name"], fmt.Sprint(me["accountId"])[:10], me["displayName"], me["emailAddress"])
	}

	fmt.Println("\n=== ROW: is createmeta still served on Cloud? ===")
	show("GET /issue/createmeta (v2, legacy shape)", "/rest/api/2/issue/createmeta")
	var proj map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/project/search", nil, &proj); err != nil {
		fmt.Println("   project/search ERR", err)
	} else {
		vals, _ := proj["values"].([]any)
		fmt.Printf("   projects visible: %d\n", len(vals))
		if len(vals) > 0 {
			p0, _ := vals[0].(map[string]any)
			key := fmt.Sprint(p0["key"])
			fmt.Printf("   first project key: %s\n", key)
			show("GET /createmeta/{key}/issuetypes", "/rest/api/2/issue/createmeta/"+key+"/issuetypes")
		}
	}

	fmt.Println("\n=== ROW: Confluence Cloud base path and body formats ===")
	cf, ok := cfg.Resolution.Roles[config.RoleWiki]
	if !ok {
		t.Fatalf("%s fills no wiki role", org)
	}
	cc, err := newClient(cf.Target(), secret.Open())
	if err != nil {
		t.Fatal(err)
	}
	var page map[string]any
	if _, _, err := cc.JSONRaw(ctx,
		"/wiki/rest/api/content", map[string][]string{
			"limit": {"1"}, "expand": {"body.storage,body.atlas_doc_format,version,space"},
		}, &page); err != nil {
		fmt.Println("  /wiki/rest/api/content ERR", err)
		return
	}
	rs, _ := page["results"].([]any)
	fmt.Printf("  /wiki/rest/api/content ok, %d result(s)\n", len(rs))
	if len(rs) == 0 {
		return
	}
	r, _ := rs[0].(map[string]any)
	b, _ := r["body"].(map[string]any)
	ks := make([]string, 0, len(b))
	for k := range b {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	fmt.Printf("  body keys: %v\n", ks)
	for _, k := range []string{"storage", "atlas_doc_format"} {
		m, _ := b[k].(map[string]any)
		v, _ := m["value"].(string)
		fmt.Printf("  body.%-18s present=%-5v  starts: %.70s\n", k, v != "", v)
	}
	_ = json.Marshal
}
