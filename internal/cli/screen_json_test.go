package cli

// The screen-shaped Jira reads -- `antler issue fields --type X`,
// `antler issue transition <KEY>` with no target, `antler issue link --types` and
// `antler issue attachments` -- under --json and --json-raw.
//
// They are here together because they share one defect and one fix. Each
// reads an endpoint whose array arrives wrapped in an envelope (paging
// counts, an "expand" string) that the Python implementation has never printed: it reads
// the one array out and emits that, under both flags. When these three moved
// behind pkg/tracker they began handing back the whole envelope under
// --json-raw -- a NEW document, not the old one -- and a --json model that
// had dropped the field schema, the operations, the default flag and
// allowedValues' own identifying key, which is precisely what a caller reads
// `antler issue fields` to learn.
//
// `issue-fields --type --json-raw` and `attachments --json-raw` are graded
// against the Python implementation directly by dev/parity.py. The transition listing and
// the link types have no replay fixture (nothing under tests/fixtures/replay/
// exercises either success path), which is how the same defect went unnoticed
// on them, so this file is what stands behind those.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// transitionsServerPayload is a Data Center GET
// .../transitions?expand=transitions.fields response. The array rides inside
// an envelope carrying "expand"; the Python implementation emits d["transitions"].
const transitionsServerPayload = `{
  "expand": "transitions",
  "transitions": [
    {
      "id": "11",
      "name": "Start Progress",
      "to": {"id": "3", "name": "In Progress"},
      "fields": {
        "assignee": {"required": false, "name": "Assignee", "schema": {"type": "user"},
                     "operations": ["set"], "hasDefaultValue": true},
        "resolution": {"required": true, "name": "Resolution", "schema": {"type": "resolution"},
                       "operations": ["set"], "hasDefaultValue": false,
                       "allowedValues": [{"id": "1", "name": "Fixed"}]}
      }
    }
  ]
}`

// linkTypesServerPayload is a Data Center GET /rest/api/2/issueLinkType
// response. Same shape of problem: the array is under "issueLinkTypes", and
// the Python implementation emits that array, never the object around it.
const linkTypesServerPayload = `{
  "issueLinkTypes": [
    {"id": "10000", "name": "Blocks", "inward": "is blocked by", "outward": "blocks",
     "self": "http://jira.example.invalid/rest/api/2/issueLinkType/10000"}
  ]
}`

// createMetaTypesPayload and createMetaScreenPayload are the two createmeta
// requests `antler issue fields --type X` makes: the project's issue types (to
// resolve the name to an id, which stays raw in internal/cli for the reason
// runIssueFields' own comment gives) and then that one type's screen.
const createMetaTypesPayload = `{
  "maxResults": 100, "startAt": 0, "total": 1, "isLast": true,
  "values": [{"id": "10000", "name": "Story", "subtask": false}]
}`

const createMetaScreenPayload = `{
  "maxResults": 200, "startAt": 0, "total": 1, "isLast": true,
  "values": [
    {
      "required": true, "name": "Components", "fieldId": "components",
      "schema": {"type": "array", "items": "component"},
      "hasDefaultValue": false, "operations": ["add", "set", "remove"],
      "allowedValues": [{"id": "10100", "name": "grid"}, {"id": "10101", "name": "paging"}]
    }
  ]
}`

// screenServer answers each of the paths these three commands reach for,
// and fails the request rather than the assertion when an unexpected one
// arrives -- a command that quietly started asking for something else would
// otherwise read as a mapping bug.
func screenServer(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/transitions"):
			_, _ = w.Write([]byte(transitionsServerPayload))
		case strings.HasSuffix(p, "/issueLinkType"):
			_, _ = w.Write([]byte(linkTypesServerPayload))
		case strings.HasSuffix(p, "/issuetypes"):
			_, _ = w.Write([]byte(createMetaTypesPayload))
		case strings.Contains(p, "/issuetypes/"):
			_, _ = w.Write([]byte(createMetaScreenPayload))
		case strings.Contains(p, "/rest/api/2/issue/"):
			// The listing's own header read (summary and status), which goes
			// through the adapter like every other read on this path.
			_, _ = w.Write([]byte(`{"key":"PROJ-100","fields":{` +
				`"summary":"Wire the events grid","status":{"name":"To Do",` +
				`"statusCategory":{"key":"new"}}}}`))
		default:
			t.Errorf("unexpected request path %q", p)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func screenHarness(t *testing.T, reg registration, verb string, args ...string) string {
	t.Helper()
	h := newIssueModelHarness(t, screenServer(t))
	return h.run(t, reg, verb, args...)
}

func decodeArray(t *testing.T, out string) []map[string]any {
	t.Helper()
	var arr []map[string]any
	if err := json.Unmarshal([]byte(out), &arr); err != nil {
		t.Fatalf("output is not a JSON array: %v\noutput: %s", err, out)
	}
	return arr
}

// TestTheScreenReadsEmitTheArrayTheyHaveAlwaysEmitted pins the --json-raw
// half: "the output as it was" is the array, not the envelope it arrived
// inside. Handing back the envelope is not a passthrough of the old output;
// it is a different document, and --json-raw is the only escape hatch left
// once --json answers with the model.
func TestTheScreenReadsEmitTheArrayTheyHaveAlwaysEmitted(t *testing.T) {
	t.Run("issue transition listing", func(t *testing.T) {
		out := screenHarness(t, issueTransitionRegistration(), "transition", "PROJ-100", "--json-raw")
		arr := decodeArray(t, out)
		if len(arr) != 1 || arr[0]["id"] != "11" {
			t.Fatalf("--json-raw = %s, want the bare transitions array", out)
		}
		if _, ok := arr[0]["fields"]; !ok {
			t.Error("--json-raw dropped a transition's own fields screen")
		}
	})

	t.Run("issue link --types", func(t *testing.T) {
		out := screenHarness(t, issueLinkRegistration(), "link", "--types", "--json-raw")
		arr := decodeArray(t, out)
		if len(arr) != 1 || arr[0]["name"] != "Blocks" {
			t.Fatalf("--json-raw = %s, want the bare issueLinkTypes array", out)
		}
	})

	t.Run("issue fields --type", func(t *testing.T) {
		out := screenHarness(t, issueFieldsRegistration(), "fields",
			"--project", "PROJ", "--type", "Story", "--json-raw")
		arr := decodeArray(t, out)
		if len(arr) != 1 || arr[0]["fieldId"] != "components" {
			t.Fatalf("--json-raw = %s, want the bare createmeta values array", out)
		}
	})
}

// TestTheScreenModelCarriesWhatFieldTakes pins the --json half. `antler issue
// fields --type X` is the command an agent reads to learn what --field will
// accept, and `antler issue transition <KEY>` is the same question about a
// move: a model that names an option without naming the key that carries it
// cannot answer either, because the same option is {"name": x} on one field
// kind and {"value": x} on another.
func TestTheScreenModelCarriesWhatFieldTakes(t *testing.T) {
	t.Run("a create screen's field", func(t *testing.T) {
		out := screenHarness(t, issueFieldsRegistration(), "fields",
			"--project", "PROJ", "--type", "Story", "--json")
		arr := decodeArray(t, out)
		if len(arr) != 1 {
			t.Fatalf("--json = %s, want one field", out)
		}
		f := arr[0]
		if f["id"] != "components" || f["type"] != "component" {
			t.Errorf("field = %v, want the item kind rather than \"array\"", f)
		}
		if f["array"] != true {
			t.Error("field lost that it is array-valued, which is what makes --field comma-separated")
		}
		if f["hasDefaultValue"] != false {
			t.Errorf("hasDefaultValue = %v, want false", f["hasDefaultValue"])
		}
		ops, _ := f["operations"].([]any)
		if len(ops) != 3 {
			t.Errorf("operations = %v, want the screen's three", f["operations"])
		}
		av, _ := f["allowedValues"].([]any)
		if len(av) != 2 {
			t.Fatalf("allowedValues = %v, want two", f["allowedValues"])
		}
		first, _ := av[0].(map[string]any)
		if first["label"] != "grid" || first["key"] != "name" || first["id"] != "10100" {
			t.Errorf("allowedValues[0] = %v, want label/key/id for the option", first)
		}
	})

	t.Run("a transition's own screen", func(t *testing.T) {
		out := screenHarness(t, issueTransitionRegistration(), "transition", "PROJ-100", "--json")
		arr := decodeArray(t, out)
		if len(arr) != 1 {
			t.Fatalf("--json = %s, want one transition", out)
		}
		fields, _ := arr[0]["fields"].([]any)
		if len(fields) != 2 {
			t.Fatalf("transition fields = %v, want the whole screen", arr[0]["fields"])
		}
		// The screen keeps the server's own key order, which is what the
		// text listing's "requires:" hint prints in.
		first, _ := fields[0].(map[string]any)
		if first["id"] != "assignee" {
			t.Errorf("fields[0] = %v, want assignee first (the object's own key order)", first)
		}
		second, _ := fields[1].(map[string]any)
		if second["required"] != true {
			t.Errorf("fields[1] = %v, want resolution required", second)
		}
	})
}

// TestTheTransitionListingHeaderComesFromTheAdapter pins the issue half of
// the no-target listing: the summary and the current status are a read like
// any other, and come back through tracker.Issues rather than from a request
// internal/cli builds and decodes itself.
func TestTheTransitionListingHeaderComesFromTheAdapter(t *testing.T) {
	out := screenHarness(t, issueTransitionRegistration(), "transition", "PROJ-100")
	if !strings.Contains(out, "Wire the events grid") {
		t.Errorf("listing = %q, want the issue's summary in its header", out)
	}
	if !strings.Contains(out, "now: To Do") {
		t.Errorf("listing = %q, want the issue's current status in its header", out)
	}
	if !strings.Contains(out, "requires: resolution") {
		t.Errorf("listing = %q, want the required field id derived from the screen", out)
	}
}

// attachmentsServerPayload is the issue response `antler issue attachments`
// reads: the array it prints is nested two levels down, under fields.
const attachmentsServerPayload = `{
  "key": "PROJ-100",
  "fields": {
    "attachment": [
      {"id": "9", "filename": "log.txt", "size": 1536, "mimeType": "text/plain",
       "created": "2026-09-02T09:00:00.000+0000",
       "author": {"name": "a.dev", "displayName": "A Dev"},
       "self": "http://jira.example.invalid/rest/api/2/attachment/9"}
    ]
  }
}`

// TestAttachmentsEmitsTheArrayAndTheModel covers the read that the plan
// missed: `antler issue attachments` built and decoded its own request in
// internal/cli while its sibling `attachment-get` went through the adapter,
// and it passed env.Opts.JSON to EmitRaw, so --json-raw printed TEXT where
// every other migrated Jira read printed JSON.
func TestAttachmentsEmitsTheArrayAndTheModel(t *testing.T) {
	serve := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(attachmentsServerPayload))
	}

	t.Run("--json-raw gives the attachment array, not the issue envelope", func(t *testing.T) {
		h := newIssueModelHarness(t, serve)
		out := h.run(t, attachmentsRegistration(), "attachments", "PROJ-100", "--json-raw")
		arr := decodeArray(t, out)
		if len(arr) != 1 || arr[0]["filename"] != "log.txt" {
			t.Fatalf("--json-raw = %s, want the bare attachment array", out)
		}
		if _, ok := arr[0]["self"]; !ok {
			t.Error("--json-raw should still carry the server's own keys")
		}
	})

	t.Run("--json gives the model", func(t *testing.T) {
		h := newIssueModelHarness(t, serve)
		out := h.run(t, attachmentsRegistration(), "attachments", "PROJ-100", "--json")
		arr := decodeArray(t, out)
		if len(arr) != 1 {
			t.Fatalf("--json = %s, want one attachment", out)
		}
		a := arr[0]
		if a["id"] != "9" || a["filename"] != "log.txt" || a["mimeType"] != "text/plain" {
			t.Errorf("attachment = %v", a)
		}
		if a["size"] != float64(1536) {
			t.Errorf("size = %v, want 1536", a["size"])
		}
		author, _ := a["author"].(map[string]any)
		if author["displayName"] != "A Dev" {
			t.Errorf("author = %v, want the normalised user", a["author"])
		}
	})

	t.Run("the text listing still reads the model", func(t *testing.T) {
		h := newIssueModelHarness(t, serve)
		out := h.run(t, attachmentsRegistration(), "attachments", "PROJ-100")
		for _, want := range []string{"1 attachment", "log.txt", "1.5 KB", "A Dev"} {
			if !strings.Contains(out, want) {
				t.Errorf("listing = %q, want it to contain %q", out, want)
			}
		}
	})
}

// `issue transitions <KEY>` is the transition listing as a read command of its
// own, so it has a read tool over MCP and the queue never sees it. It prints
// exactly what the write's no-target form prints, in every output mode.
func TestTheTransitionsReadPrintsWhatTheNoTargetWritePrints(t *testing.T) {
	for _, mode := range [][]string{{}, {"--json"}, {"--json-raw"}} {
		read := screenHarness(t, issueTransitionsRegistration(), "transitions", append([]string{"PROJ-100"}, mode...)...)
		write := screenHarness(t, issueTransitionRegistration(), "transition", append([]string{"PROJ-100"}, mode...)...)
		if read == "" || read != write {
			t.Errorf("%v: read %q, write's no-target form %q", mode, read, write)
		}
	}
	if issueTransitionsRegistration().writes != scopeRead {
		t.Fatal("issue transitions must be a read")
	}
}
