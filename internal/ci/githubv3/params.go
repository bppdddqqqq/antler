package githubv3

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// A workflow's dispatch inputs exist only in its YAML file: GitHub has no
// endpoint for them. ci run's contract is every parameter shown with its
// value before it is sent, or nothing, so the file is read and parsed with a
// real YAML parser (spec D8). A hand-written reader for the
// on.workflow_dispatch.inputs subset was refused: quoting, block scalars,
// flow collections, anchors and on's three spellings make it the riskiest
// code in the feature, and a wrong default in a confirmation is the very
// failure the run contract exists to prevent.
//
// The file is parsed into yaml.Node, never map[string]any. A scalar's literal
// text is Node.Value, so a default written 1.10 stays "1.10" rather than
// becoming the float 1.1; and nothing is expanded, so an alias cannot make a
// small file large.

// wireContents is the contents API's answer for a file.
type wireContents struct {
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

// errNotFollowed is the refusal of what the reader will not interpret: an
// anchor's, alias's or merge key's meaning depends on text elsewhere, and a
// tag on what follows it -- each a way to be half-understood.
const errNotFollowed = "uses YAML anchors, aliases, merge keys or tags, which antler does not follow; see its inputs on GitHub"

// contentsURL escapes each segment of a repository path once and keeps the
// "/" between them, as /contents/{path} takes it.
func contentsURL(p ci.JobPath, file string) string {
	parts := strings.Split(file, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return repoURL(p) + "/contents/" + strings.Join(parts, "/")
}

// Params reads a workflow's workflow_dispatch inputs: at its default branch
// for a workflow, at the branch for a branch view.
func (a *Adapter) Params(ctx context.Context, p ci.JobPath) ([]ci.ParamDef, error) {
	if err := needWorkflow(p); err != nil {
		return nil, err
	}
	w, err := a.workflow(ctx, p)
	if err != nil {
		return nil, err
	}
	return a.params(ctx, p, w)
}

// params is Params for workflow w, already read: a dispatch reads it once for
// its state and once more would be a request with nothing new in it.
func (a *Adapter) params(ctx context.Context, p ci.JobPath, w wireWorkflow) ([]ci.ParamDef, error) {
	if isDynamic(w) {
		return nil, fmt.Errorf("workflow %s (%q) is one of GitHub's own, with no file in the repository and no workflow_dispatch trigger, so it cannot be run by hand",
			shown(p[:3]), w.Path)
	}
	at := "its default branch"
	var q url.Values
	if len(p) == 4 {
		// Fully qualified, as the dispatch's ref is (writer.go's branchRef):
		// a bare name is resolved by GitHub as a branch or a tag, and a tag
		// of the branch's name would make the inputs shown and the file run
		// two different files.
		q = url.Values{"ref": {branchRef(p)}}
		at = fmt.Sprintf("branch %q", p[3])
	}
	var c wireContents
	if _, err := a.get(ctx, contentsURL(p, w.Path), q, &c); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob, fmt.Sprintf("the file %q of workflow %s at %s", w.Path, shown(p[:3]), at))
	}
	switch c.Encoding {
	case "base64":
	case "none":
		// GitHub's answer for a file over 1 MB: the metadata, no content.
		return nil, fmt.Errorf("workflow %s: its file %q is over 1 MB, which GitHub's contents API does not return; see its inputs on GitHub",
			shown(p[:3]), w.Path)
	default:
		return nil, fmt.Errorf("workflow %s: its file %q came back in encoding %q, which antler does not read", shown(p[:3]), w.Path, c.Encoding)
	}
	// GitHub wraps the base64 at 60 characters.
	src, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(c.Content))
	if err != nil {
		return nil, fmt.Errorf("workflow %s: its file %q is not valid base64: %v", shown(p[:3]), w.Path, err)
	}
	defs, err := dispatchInputs(src)
	if errors.Is(err, errNoDispatch) {
		return nil, fmt.Errorf("workflow %s has no workflow_dispatch trigger at %s, so it cannot be run by hand there", shown(p[:3]), at)
	}
	if err != nil {
		return nil, fmt.Errorf("workflow %s: its file %q %w", shown(p[:3]), w.Path, err)
	}
	return defs, nil
}

var errNoDispatch = errors.New("no workflow_dispatch trigger")

// dispatchInputs is the inputs of src's workflow_dispatch trigger, in the
// file's order; a trigger with no inputs is an empty list. Each error but
// errNoDispatch reads after "its file <path>".
func dispatchInputs(src []byte) ([]ci.ParamDef, error) {
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("is empty")
		}
		return nil, fmt.Errorf("is not YAML antler can read: %v", err)
	}
	var more yaml.Node
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, errors.New("holds more than one YAML document, which antler does not read")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("is not a YAML mapping, as a workflow is")
	}
	root := doc.Content[0]
	// The root's own keys are checked too: a merge key there could carry on
	// in from elsewhere, and its absence would then be a false "no trigger".
	for i := 0; i < len(root.Content); i += 2 {
		if !followed(root.Content[i]) {
			return nil, errors.New(errNotFollowed)
		}
	}
	// YAML 1.1 reads a bare on as true; yaml.v3 keeps 1.2's core schema, in
	// which it is the string "on" (TestOnIsReadAsAKeyNotABoolean), and a
	// quoted "on" is the same key.
	on, err := lookup(root, "on")
	if err != nil {
		return nil, err
	}
	if on == nil {
		return nil, errNoDispatch
	}
	if !followedTree(on) {
		return nil, errors.New(errNotFollowed)
	}
	switch on.Kind {
	case yaml.ScalarNode:
		if on.Value == "workflow_dispatch" {
			return []ci.ParamDef{}, nil
		}
		return nil, errNoDispatch
	case yaml.SequenceNode:
		for _, e := range on.Content {
			if e.Kind == yaml.ScalarNode && e.Value == "workflow_dispatch" {
				return []ci.ParamDef{}, nil
			}
		}
		return nil, errNoDispatch
	case yaml.MappingNode:
	default:
		return nil, errors.New("has an on: that is neither a name, a list nor a mapping")
	}
	wd, err := lookup(on, "workflow_dispatch")
	if err != nil {
		return nil, err
	}
	if wd == nil {
		// lookup answers nil for an absent key; a key present with no value
		// is a null scalar, the trigger with no inputs.
		return nil, errNoDispatch
	}
	if isNull(wd) {
		return []ci.ParamDef{}, nil
	}
	if wd.Kind != yaml.MappingNode {
		return nil, errors.New("has a workflow_dispatch: that is not a mapping")
	}
	inputs, err := lookup(wd, "inputs")
	if err != nil {
		return nil, err
	}
	if inputs == nil || isNull(inputs) {
		return []ci.ParamDef{}, nil
	}
	if inputs.Kind != yaml.MappingNode {
		return nil, errors.New("has workflow_dispatch inputs: that are not a mapping")
	}
	defs := []ci.ParamDef{}
	seen := map[string]bool{}
	for i := 0; i+1 < len(inputs.Content); i += 2 {
		k, v := inputs.Content[i], inputs.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			return nil, errors.New("has a workflow_dispatch input whose name is not a scalar")
		}
		if seen[k.Value] {
			return nil, fmt.Errorf("names workflow_dispatch input %q twice", k.Value)
		}
		seen[k.Value] = true
		d, err := toInput(k.Value, v)
		if err != nil {
			return nil, err
		}
		defs = append(defs, d)
	}
	return defs, nil
}

// toInput maps one input (spec D8). Class is its type, absent meaning string,
// GitHub's default. number and environment are KindUnsupported: a number's
// validation and an environment's meaning are GitHub's, not checked here, so
// ResolveRun refuses them by its existing wording.
func toInput(name string, v *yaml.Node) (ci.ParamDef, error) {
	d := ci.ParamDef{Name: name, Class: "string", Kind: ci.KindString}
	if isNull(v) {
		return d, nil
	}
	if v.Kind != yaml.MappingNode {
		return d, fmt.Errorf("has workflow_dispatch input %q that is not a mapping", name)
	}
	field := func(key string) (*yaml.Node, error) { return lookup(v, key) }
	typ, err := field("type")
	if err != nil {
		return d, err
	}
	if typ != nil && !isNull(typ) {
		if typ.Kind != yaml.ScalarNode {
			return d, fmt.Errorf("gives workflow_dispatch input %q a type that is not a name", name)
		}
		d.Class = typ.Value
	}
	if desc, err := field("description"); err != nil {
		return d, err
	} else if desc != nil && desc.Kind == yaml.ScalarNode && !isNull(desc) {
		d.Description = desc.Value
	}
	switch d.Class {
	case "string":
		d.Kind = ci.KindString
	case "boolean":
		d.Kind = ci.KindBoolean
	case "choice":
		d.Kind = ci.KindChoice
		opts, err := field("options")
		if err != nil {
			return d, err
		}
		// A choice with no list of options has no value ResolveRun could
		// accept, and its refusal would then blame each value in turn; the
		// file is what is wrong, so it is named.
		if opts == nil || opts.Kind != yaml.SequenceNode || len(opts.Content) == 0 {
			return d, fmt.Errorf("gives workflow_dispatch input %q no options", name)
		}
		d.Choices = []string{}
		for _, o := range opts.Content {
			if o.Kind != yaml.ScalarNode {
				return d, fmt.Errorf("gives workflow_dispatch input %q an option that is not a value", name)
			}
			d.Choices = append(d.Choices, o.Value)
		}
	default:
		d.Kind = ci.KindUnsupported
		return d, nil
	}
	def, err := field("default")
	if err != nil {
		return d, err
	}
	d.Default = defaultOf(d, def)
	return d, nil
}

// defaultOf keeps a default only when it is a valid value of d's kind and
// holds no ${{ -- an expression is evaluated by GitHub, and is not a value
// antler can show. Without one ResolveRun asks for --param, whether or not
// the input is required: GitHub's own fill-in for an unset optional input is
// not something antler shows.
func defaultOf(d ci.ParamDef, n *yaml.Node) *string {
	if n == nil || n.Kind != yaml.ScalarNode || isNull(n) || strings.Contains(n.Value, "${{") {
		return nil
	}
	v := n.Value
	switch d.Kind {
	case ci.KindBoolean:
		// YAML 1.2's booleans; yes and on are strings to it and are no
		// default antler can vouch for.
		switch v {
		case "true", "True", "TRUE":
			v = "true"
		case "false", "False", "FALSE":
			v = "false"
		default:
			return nil
		}
	case ci.KindChoice:
		ok := false
		for _, c := range d.Choices {
			ok = ok || c == v
		}
		if !ok {
			return nil
		}
	}
	return &v
}

// lookup is mapping m's value for key, nil when absent, refusing a key given
// twice: which of the two GitHub honours is not antler's to guess.
func lookup(m *yaml.Node, key string) (*yaml.Node, error) {
	var found *yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if k.Kind == yaml.ScalarNode && k.Value == key {
			if found != nil {
				return nil, fmt.Errorf("names %q twice in one mapping", key)
			}
			found = m.Content[i+1]
		}
	}
	return found, nil
}

// isNull is a scalar YAML reads as null: no value, ~ or null.
func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null"
}

// followed is whether n itself is something the reader interprets: no
// anchor, not an alias, not a merge key, no explicit tag.
func followed(n *yaml.Node) bool {
	return n.Anchor == "" && n.Kind != yaml.AliasNode && n.Style&yaml.TaggedStyle == 0 &&
		!(n.Kind == yaml.ScalarNode && n.Tag == "!!merge")
}

func followedTree(n *yaml.Node) bool {
	if !followed(n) {
		return false
	}
	for _, c := range n.Content {
		if !followedTree(c) {
			return false
		}
	}
	return true
}

var _ ci.ParamReader = (*Adapter)(nil)
