package markup

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHTMLToBlocksKeepsAPagesStructure(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"words and links", `<h2>Setup</h2><p>Run <strong>this</strong> &amp; <a href="https://example.invalid/a">that</a>&nbsp;now.</p>`,
			`[{"kind":"heading","level":2,"spans":[{"text":"Setup"}]},{"kind":"paragraph","spans":[{"text":"Run "},{"text":"this","bold":true},{"text":" \u0026 "},{"text":"that","url":"https://example.invalid/a"},{"text":" now."}]}]`},
		{"nested lists", `<ol><li><p>One</p><ul><li>Inner</li></ul></li><li>Two</li></ol>`,
			`[{"kind":"item","number":1,"spans":[{"text":"One"}]},{"kind":"item","level":1,"spans":[{"text":"Inner"}]},{"kind":"item","number":2,"spans":[{"text":"Two"}]}]`},
		{"tasks", `<ac:task-list><ac:task><ac:task-id>7</ac:task-id><ac:task-status>complete</ac:task-status><ac:task-body><span>Ship</span></ac:task-body></ac:task></ac:task-list>`,
			`[{"kind":"item","done":true,"spans":[{"text":"Ship"}]}]`},
		{"code", `<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">sh</ac:parameter><ac:plain-text-body><![CDATA[if a < b; then
  echo "x"
fi]]></ac:plain-text-body></ac:structured-macro>`,
			`[{"kind":"code","text":"if a \u003c b; then\n  echo \"x\"\nfi","name":"sh"}]`},
		{"callout", `<ac:structured-macro ac:name="warning"><ac:parameter ac:name="title">Careful</ac:parameter><ac:rich-text-body><p>Hot</p></ac:rich-text-body></ac:structured-macro>`,
			`[{"kind":"callout","name":"warning","title":"Careful","blocks":[{"kind":"paragraph","spans":[{"text":"Hot"}]}]}]`},
		{"table", `<table><colgroup><col /></colgroup><tbody><tr><th>Name</th><th>Port</th></tr><tr><td><p>web</p></td><td><ul><li>80</li><li>443</li></ul></td></tr></tbody></table>`,
			`[{"kind":"table","rows":[[{"header":true,"spans":[{"text":"Name"}]},{"header":true,"spans":[{"text":"Port"}]}],[{"spans":[{"text":"web"}]},{"spans":[{"text":"• "},{"text":"80"},{"text":"\n"},{"text":"• "},{"text":"443"}]}]]}]`},
		{"page link", `<p>See <ac:link><ri:page ri:space-key="DOC" ri:content-title="Runbook" /><ac:plain-text-link-body><![CDATA[the runbook]]></ac:plain-text-link-body></ac:link></p>`,
			`[{"kind":"paragraph","spans":[{"text":"See "},{"text":"the runbook","pageTitle":"Runbook","pageSpace":"DOC"}]}]`},
		{"image", `<p><ac:image ac:alt="Plan"><ri:attachment ri:filename="plan.png" /></ac:image></p>`,
			`[{"kind":"image","name":"plan.png","title":"Plan"}]`},
		{"an unknown macro shows its name and what it holds", `<ac:structured-macro ac:name="gliffy"><ac:rich-text-body><p>Inside</p></ac:rich-text-body></ac:structured-macro>`,
			`[{"kind":"macro","name":"gliffy","blocks":[{"kind":"paragraph","spans":[{"text":"Inside"}]}]}]`},
	} {
		got, _ := json.Marshal(HTMLToBlocks(tc.in))
		if string(got) != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

func TestHTMLToBlocksNeverLosesAPageItCannotParse(t *testing.T) {
	for _, in := range []string{
		`<p>Kept <b>words</p><p>after</p>`,
		`<p>Kept words</p></div><p>after</p>`,
		`<p>Kept words <![CDATA[ after`,
		`<p>Kept words</p><p>a < b after</p>`,
		strings.Repeat("<div>", 5000) + "Kept words" + strings.Repeat("</div>", 5000) + "<p>after</p>",
	} {
		b, _ := json.Marshal(HTMLToBlocks(in))
		if got := string(b); !strings.Contains(got, "words") {
			t.Errorf("%.60q lost its words: %.200s", in, got)
		}
	}
}
