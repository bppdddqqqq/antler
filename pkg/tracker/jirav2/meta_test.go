package jirav2

import (
	"context"
	"reflect"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

func TestMeIdentifiesByNameAndAsksMyself(t *testing.T) {
	a, asked := harness(t, `{"name":"a.person","displayName":"A Person","emailAddress":"a@example.invalid"}`)
	u, err := a.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "a.person" || u.DisplayName != "A Person" {
		t.Fatalf("user = %+v", u)
	}
	if want := "/rest/api/2/myself"; len(*asked) != 1 || (*asked)[0] != want {
		t.Fatalf("asked %v, want [%s]", *asked, want)
	}
}

// whose() treats a response identifying nobody as a failure, and it is right
// to: printing OK beside "None (None)" is how a dead VPN once read as a
// working setup. The adapter has to preserve that, not paper over it.
func TestMeRefusesAResponseThatIdentifiesNobody(t *testing.T) {
	a, _ := harness(t, `{}`)
	if _, err := a.Me(context.Background()); err == nil {
		t.Fatal("an empty /myself must be an error, not an empty user")
	}
}

// Me memoises: a second call must not ask the server again, because one
// process is one run and the identity cannot change mid-process.
func TestMeMemoisesAndAsksOnlyOnce(t *testing.T) {
	a, asked := harness(t, `{"name":"a.person","displayName":"A Person"}`)
	if _, err := a.Me(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Me(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("asked %v, want exactly one request", *asked)
	}
}

// FieldMap lowercases display names, skips a field with no id, and asks the
// server's own field list -- never a hardcoded id, because a custom field's
// id is a different number on every deployment.
func TestFieldMapLowercasesAndSkipsFieldsWithNoID(t *testing.T) {
	a, asked := harness(t, `[
		{"id":"summary","name":"Summary"},
		{"id":"customfield_99999","name":"Sample Criteria"},
		{"id":"","name":"No Id At All"}
	]`)
	m, err := a.FieldMap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"summary": "summary", "sample criteria": "customfield_99999"}
	if len(m) != len(want) {
		t.Fatalf("got %v, want %v", m, want)
	}
	for k, v := range want {
		if m[k] != v {
			t.Fatalf("got %v, want %v", m, want)
		}
	}
	if want := "/rest/api/2/field"; len(*asked) != 1 || (*asked)[0] != want {
		t.Fatalf("asked %v, want [%s]", *asked, want)
	}
}

// CreateMeta collapses each field's allowedValues to the one label --field
// takes back (value, then name, then key), and an entry naming none of the
// three renders as the literal "None" rather than an empty string -- the
// same reduction the Python implementation's own firstOf makes, matching what a value
// screen has always meant when an entry could name nothing.
func TestCreateMetaMapsFieldsAndAsksTheRightPath(t *testing.T) {
	a, asked := requestHarness(t, `{"values":[
		{"required":true,"schema":{"type":"string"},"name":"Summary","fieldId":"summary"},
		{"required":false,"schema":{"type":"array","items":"string"},"name":"Labels","fieldId":"labels",
		 "allowedValues":[{"value":"a-label"},{"name":"b-label"},{"id":7,"nothing":"unreadable"}]}
	]}`)
	fs, err := a.CreateMeta(context.Background(), "PROJ", "10000")
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 2 {
		t.Fatalf("got %d fields, want 2: %+v", len(fs), fs)
	}
	if fs[0].ID != "summary" || fs[0].Name != "Summary" || !fs[0].Required || fs[0].Type != "string" {
		t.Fatalf("summary field = %+v", fs[0])
	}
	if fs[1].Required {
		t.Fatalf("labels field = %+v, want required=false", fs[1])
	}
	if fs[1].Type != "string" {
		t.Fatalf("labels field type = %q, want the schema's items (string), not its own type (array)", fs[1].Type)
	}
	if !fs[1].Array {
		t.Fatalf("labels field = %+v, want Array=true for a schema with items", fs[1])
	}
	if fs[0].Array {
		t.Fatalf("summary field = %+v, want Array=false for a schema with no items", fs[0])
	}
	// Key is kept alongside the label because {"name": x} and {"value": x}
	// are not interchangeable in a write, and nothing else on the model says
	// which one this field wants. A numeric option still renders: the third
	// entry's own id is 7, not "7".
	wantAllowed := []tracker.AllowedValue{
		{Label: "a-label", Key: "value"},
		{Label: "b-label", Key: "name"},
		{Label: "None", ID: "7"},
	}
	if !reflect.DeepEqual(fs[1].AllowedValues, wantAllowed) {
		t.Fatalf("allowedValues = %+v, want %+v", fs[1].AllowedValues, wantAllowed)
	}
	wantPath := "/rest/api/2/issue/createmeta/PROJ/issuetypes/10000"
	if len(*asked) != 1 || (*asked)[0].Path != wantPath {
		t.Fatalf("asked %v, want [%s]", *asked, wantPath)
	}
	if got := (*asked)[0].Query().Get("maxResults"); got != "200" {
		t.Fatalf("maxResults = %q, want 200", got)
	}
}

// Transitions carries each transition's own required field ids, in the
// fields object's own key order, because that order is what the no-target
// listing's "requires:" hint prints -- a Go map here would scramble it, the
// same trap jira_fieldmeta.go's fieldMeta type exists to avoid for the write
// side of this same command.
func TestTransitionsMapsToNameAndRequiredFieldsInOrder(t *testing.T) {
	a, asked := requestHarness(t, `{"expand":"transitions","transitions":[
		{"id":"11","name":"Start Progress","to":{"id":"3","name":"In Progress"},
		 "fields":{
			"assignee":{"required":false,"name":"Assignee","schema":{"type":"user"}},
			"resolution":{"required":true,"name":"Resolution","schema":{"type":"resolution"},
			              "allowedValues":[{"id":"1","name":"Fixed"}]},
			"summary":{"required":true,"name":"Summary","schema":{"type":"string"},"operations":["set"]}}},
		{"id":"21","name":"Done","to":{"id":"5","name":"Done"},"fields":{}}
	]}`)
	ts, err := a.Transitions(context.Background(), "ABC-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 {
		t.Fatalf("got %d transitions, want 2: %+v", len(ts), ts)
	}
	if ts[0].ID != "11" || ts[0].Name != "Start Progress" || ts[0].ToName != "In Progress" {
		t.Fatalf("transition[0] = %+v", ts[0])
	}
	// The whole screen is carried, in the object's own key order, and the
	// required half is derived from it: `antler issue transition <KEY>` prints
	// the ids, and --json hands a caller what --field will accept on the
	// move it is about to make.
	wantScreen := []tracker.FieldSchema{
		{ID: "assignee", Name: "Assignee", Required: false, Type: "user"},
		{ID: "resolution", Name: "Resolution", Required: true, Type: "resolution",
			AllowedValues: []tracker.AllowedValue{{Label: "Fixed", Key: "name", ID: "1"}}},
		{ID: "summary", Name: "Summary", Required: true, Type: "string", Operations: []string{"set"}},
	}
	if !reflect.DeepEqual(ts[0].Fields, wantScreen) {
		t.Fatalf("fields = %+v, want %+v (order matters)", ts[0].Fields, wantScreen)
	}
	wantRequires := []string{"resolution", "summary"}
	if !reflect.DeepEqual(ts[0].Requires(), wantRequires) {
		t.Fatalf("requires = %v, want %v (order matters)", ts[0].Requires(), wantRequires)
	}
	if len(ts[1].Requires()) != 0 {
		t.Fatalf("transition[1].Requires() = %v, want none", ts[1].Requires())
	}
	wantPath := "/rest/api/2/issue/ABC-1/transitions"
	if len(*asked) != 1 || (*asked)[0].Path != wantPath {
		t.Fatalf("asked %v, want [%s]", *asked, wantPath)
	}
	if got := (*asked)[0].Query().Get("expand"); got != "transitions.fields" {
		t.Fatalf("expand = %q, want transitions.fields -- without it the fields object never arrives", got)
	}
}

// LinkTypes maps the issueLinkTypes array and asks the one path -- no query
// string, unlike CreateMeta and Transitions.
func TestLinkTypesMapsAndAsksTheRightPath(t *testing.T) {
	a, asked := harness(t, `{"issueLinkTypes":[
		{"id":"10000","name":"Blocks","inward":"is blocked by","outward":"blocks"},
		{"id":"10001","name":"Relates","inward":"relates to","outward":"relates to"}
	]}`)
	lt, err := a.LinkTypes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(lt) != 2 {
		t.Fatalf("got %d link types, want 2: %+v", len(lt), lt)
	}
	if lt[0].ID != "10000" || lt[0].Name != "Blocks" || lt[0].Inward != "is blocked by" || lt[0].Outward != "blocks" {
		t.Fatalf("linktype[0] = %+v", lt[0])
	}
	if want := "/rest/api/2/issueLinkType"; len(*asked) != 1 || (*asked)[0] != want {
		t.Fatalf("asked %v, want [%s]", *asked, want)
	}
}

// /rest/api/2 is served by Cloud as well as Data Center -- measured in P0 --
// and the one field that differs is the identity: Cloud removed usernames
// from every API version, so `name` is absent and `accountId` is what
// identifies the account.
//
// Before this, `antler whoami` against a working Cloud token printed "the server
// did not identify the owner of this PAT. Is the VPN up?" -- a 200 response
// reported as an unreachable host. The rail is "identifies nobody", and a
// login is one of two ways to be identified, not the only one.
func TestMeAcceptsEitherIdentityAndRefusesNeither(t *testing.T) {
	for _, c := range []struct {
		name, body, wantID string
		wantErr            bool
	}{
		{
			name: "Data Center identifies by login",
			body: `{"name":"a.user","displayName":"A User","emailAddress":"a@x.invalid"}`, wantID: "a.user",
		},
		{
			name: "Cloud identifies by accountId",
			body: `{"accountId":"712020:abc","displayName":"A User","emailAddress":"a@x.invalid"}`, wantID: "712020:abc",
		},
		{
			// A login wins where both are present, so Data Center's own
			// answer does not change on a server that grows an accountId.
			name: "a login wins over an accountId",
			body: `{"name":"a.user","accountId":"712020:abc","displayName":"A User"}`, wantID: "a.user",
		},
		{
			name: "neither is still a failure", body: `{"displayName":"A User"}`, wantErr: true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := harness(t, c.body)
			u, err := a.Me(context.Background())
			if c.wantErr {
				if err == nil {
					t.Fatalf("a response identifying nobody returned %+v", u)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if u.ID != c.wantID {
				t.Errorf("ID is %q, want %q", u.ID, c.wantID)
			}
		})
	}
}
