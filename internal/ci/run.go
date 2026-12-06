package ci

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The kinds of parameter definition. A run can send the first four; every
// other kind -- a password, a file, a run, a credential, a plugin's own type
// -- is KindUnsupported, and a job that defines one is refused rather than
// started with that parameter left for the server to fill in unseen.
const (
	KindString      = "string"
	KindText        = "text"
	KindBoolean     = "boolean"
	KindChoice      = "choice"
	KindUnsupported = "unsupported"
)

// ParamDef is one parameter a job defines.
type ParamDef struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Class is the server's own type for it.
	Class string `json:"class"`
	// Default is the value a build gets when nobody sets it: nil when the
	// server named none, and always nil for KindUnsupported, whose default
	// may be a secret and is never one a run could send.
	Default     *string  `json:"default"`
	Choices     []string `json:"choices,omitempty"`
	Description string   `json:"description,omitempty"`
}

// ParamReader is an optional capability: a job's parameter definitions. A
// server without them is asked by type assertion and refused by name.
type ParamReader interface {
	Params(ctx context.Context, p JobPath) ([]ParamDef, error)
}

// Override is one --param NAME=VALUE.
type Override struct {
	Name, Value string
}

// ParseOverrides splits each NAME=VALUE at its first "=", so a value may hold
// one. It refuses, all at once, one with no "=", one with an empty name, and
// a name given twice: which of two values was meant is not antler's to pick.
func ParseOverrides(raw []string) ([]Override, error) {
	out := make([]Override, 0, len(raw))
	seen := map[string]bool{}
	var bad []string
	for _, r := range raw {
		name, value, ok := strings.Cut(r, "=")
		switch {
		case !ok:
			bad = append(bad, fmt.Sprintf(`--param %q: no "=" in it; write NAME=VALUE`, r))
		case name == "":
			bad = append(bad, fmt.Sprintf(`--param %q: the name before "=" is empty`, r))
		case seen[name]:
			bad = append(bad, fmt.Sprintf(`--param %q: %q is given twice`, r, name))
		default:
			seen[name] = true
			out = append(out, Override{Name: name, Value: value})
		}
	}
	if len(bad) > 0 {
		return nil, errors.New(strings.Join(bad, "\n"))
	}
	return out, nil
}

// ParamSource is where a run's parameter got its value.
type ParamSource string

const (
	SourceDefault ParamSource = "default"
	SourceBuild   ParamSource = "from"
	SourceSet     ParamSource = "set"
)

// RunParam is one parameter a run sends, and where its value came from.
type RunParam struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Class is the definition's class; it is not sent.
	Class  string      `json:"class"`
	Source ParamSource `json:"source"`
	// NotInBuild marks a default taken because the build the run starts
	// from did not have this parameter.
	NotInBuild bool `json:"notInBuild,omitempty"`
}

// RunPlan is what a run will send: every parameter the job defines, each
// with its value. A plan exists only when every one of them has a value
// antler can send; ResolveRun refuses otherwise.
type RunPlan struct {
	Job JobPath `json:"job"`
	// JobURL is the job's page, for the confirmation.
	JobURL string `json:"-"`
	// From is the build whose values were the base, or nil.
	From   *Build     `json:"from,omitempty"`
	Params []RunParam `json:"parameters"`
}

// BuildValue is one parameter a build ran with: its value as it would be
// sent back, or Why it cannot be.
type BuildValue struct {
	Name, Class, Value, Why string
}

// ErrRunRefused marks a run refused before anything was asked or sent.
var ErrRunRefused = errors.New("a parameter has no value antler can send")

// RunRefused names every parameter that stops a run, with its type and why.
// Names, classes and values are server or user text, quoted with %q.
type RunRefused struct {
	Job    JobPath
	From   int
	Params []UnsendableParam
}

func (e *RunRefused) Error() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "refusing to run %q", strings.Join(e.Job, "/"))
	if e.From > 0 {
		fmt.Fprintf(&sb, " from #%d", e.From)
	}
	sb.WriteString(": a run sends every parameter the job defines, each with a value shown before it is sent, or nothing.")
	for _, p := range e.Params {
		if p.Class == "" {
			fmt.Fprintf(&sb, "\n  parameter %q: %s", p.Name, p.Why)
		} else {
			fmt.Fprintf(&sb, "\n  parameter %q is a %q: %s", p.Name, p.Class, p.Why)
		}
	}
	for _, p := range e.Params {
		if strings.HasPrefix(p.Why, unsendableType) {
			sb.WriteString("\n  Start it from the CI server's web UI, where those values can be entered.")
			break
		}
	}
	return sb.String()
}

func (e *RunRefused) Unwrap() error { return ErrRunRefused }

const unsendableType = "not a type antler can send"

// ResolveRun decides every parameter's value: an override, else the value
// build from ran with (when from is not nil, ran holding its parameters),
// else the job's default. It checks everything before returning, and refuses
// with every problem at once: an override the job does not define, a boolean
// that is not true or false, a choice that is not among the choices, a
// parameter of a type it cannot send, one with no value to send, and -- from
// a build -- a parameter the build ran with that the job no longer defines.
func ResolveRun(job JobPath, defs []ParamDef, from *Build, ran []BuildValue, overrides []Override) (*RunPlan, error) {
	plan := &RunPlan{Job: job, From: from, Params: []RunParam{}}
	var bad []UnsendableParam
	byName := map[string]ParamDef{}
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		byName[d.Name] = d
		names = append(names, d.Name)
	}
	set := map[string]string{}
	for _, o := range overrides {
		d, ok := byName[o.Name]
		if !ok {
			why := "the job defines no parameters"
			if len(names) > 0 {
				why = "the job defines no such parameter; it defines " + quoted(names)
			}
			bad = append(bad, UnsendableParam{Name: o.Name, Why: why})
			continue
		}
		set[o.Name] = o.Value
		if d.Kind == KindUnsupported {
			continue // refused below, once, for its type
		}
		if why := badValue(d, o.Value); why != "" {
			bad = append(bad, UnsendableParam{Name: d.Name, Class: d.Class, Why: fmt.Sprintf("%q %s", o.Value, why)})
		}
	}
	n := 0
	if from != nil {
		n = from.Number
	}
	ranBy := map[string]BuildValue{}
	for _, v := range ran {
		ranBy[v.Name] = v
		if _, ok := byName[v.Name]; !ok {
			bad = append(bad, UnsendableParam{Name: v.Name, Class: v.Class,
				Why: fmt.Sprintf("#%d ran with it, but the job no longer defines it", n)})
		}
	}
	for _, d := range defs {
		if d.Kind == KindUnsupported {
			bad = append(bad, UnsendableParam{Name: d.Name, Class: d.Class, Why: unsendableType + " (antler sends only string, text, boolean and choice parameters)"})
			continue
		}
		p := RunParam{Name: d.Name, Class: d.Class}
		if v, ok := set[d.Name]; ok {
			p.Value, p.Source = v, SourceSet
			plan.Params = append(plan.Params, p)
			continue
		}
		if from != nil {
			if v, ok := ranBy[d.Name]; ok {
				if v.Why != "" {
					bad = append(bad, UnsendableParam{Name: d.Name, Class: v.Class,
						Why: fmt.Sprintf("#%d's value cannot be carried over: %s; set it with --param %s=VALUE", n, v.Why, d.Name)})
					continue
				}
				if why := badValue(d, v.Value); why != "" {
					bad = append(bad, UnsendableParam{Name: d.Name, Class: d.Class,
						Why: fmt.Sprintf("#%d's %q %s; set it with --param %s=VALUE", n, v.Value, why, d.Name)})
					continue
				}
				p.Value, p.Source = v.Value, SourceBuild
				plan.Params = append(plan.Params, p)
				continue
			}
			p.NotInBuild = true
		}
		if d.Default == nil {
			bad = append(bad, UnsendableParam{Name: d.Name, Class: d.Class,
				Why: fmt.Sprintf("the job gives no default for it; set it with --param %s=VALUE", d.Name)})
			continue
		}
		if why := badValue(d, *d.Default); why != "" {
			bad = append(bad, UnsendableParam{Name: d.Name, Class: d.Class,
				Why: fmt.Sprintf("its default %q %s; set it with --param %s=VALUE", *d.Default, why, d.Name)})
			continue
		}
		p.Value, p.Source = *d.Default, SourceDefault
		plan.Params = append(plan.Params, p)
	}
	if len(bad) > 0 {
		return nil, &RunRefused{Job: job, From: n, Params: bad}
	}
	return plan, nil
}

// badValue is why v cannot be d's value, or "".
func badValue(d ParamDef, v string) string {
	switch d.Kind {
	case KindBoolean:
		if v != "true" && v != "false" {
			return "is not true or false"
		}
	case KindChoice:
		if !slices.Contains(d.Choices, v) {
			return "is not one of its choices: " + quoted(d.Choices)
		}
	}
	return ""
}

// quoted lists server text the way the rest of a refusal names it: each item
// %q-quoted, so nothing in it can drive the terminal.
func quoted(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(q, ", ")
}
