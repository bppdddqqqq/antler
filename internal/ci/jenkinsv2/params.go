package jenkinsv2

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/internal/ci"
)

// paramsTree reads a job's parameter definitions from the
// ParametersDefinitionProperty, which Jenkins lists under property for a
// pipeline and a freestyle job alike.
const paramsTree = "property[parameterDefinitions[_class,name,description,choices,defaultParameterValue[value]]]"

// defKinds are the definition classes a run can send, and the JSON type each
// default arrives as. Every other class is ci.KindUnsupported: a password's
// value is a secret, a file's an upload, a run's another build, a
// credential's a credential id -- and a plugin's type is one nobody here has
// seen take a plain form value.
var defKinds = map[string]string{
	"hudson.model.StringParameterDefinition":  ci.KindString,
	"hudson.model.TextParameterDefinition":    ci.KindText,
	"hudson.model.BooleanParameterDefinition": ci.KindBoolean,
	"hudson.model.ChoiceParameterDefinition":  ci.KindChoice,
}

type wireParamDef struct {
	Class       string   `json:"_class"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Choices     []string `json:"choices"`
	Default     *struct {
		Value json.RawMessage `json:"value"`
	} `json:"defaultParameterValue"`
}

func (a *Adapter) Params(ctx context.Context, p ci.JobPath) ([]ci.ParamDef, error) {
	var out struct {
		Property []struct {
			Defs []wireParamDef `json:"parameterDefinitions"`
		} `json:"property"`
	}
	q := url.Values{"tree": {paramsTree}}
	if err := a.c.JSON(ctx, jobURL(p)+"/api/json", q, &out); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob)
	}
	defs := []ci.ParamDef{}
	for _, prop := range out.Property {
		for _, w := range prop.Defs {
			defs = append(defs, toParamDef(w))
		}
	}
	return defs, nil
}

// toParamDef keeps a default only for a kind a run can send, and only when it
// arrived as the JSON type that kind has: a boolean's default as "yes" is not
// a default antler can vouch for, so it is none, and a run must set it.
func toParamDef(w wireParamDef) ci.ParamDef {
	d := ci.ParamDef{Name: w.Name, Class: w.Class, Description: w.Description, Kind: ci.KindUnsupported}
	kind, ok := defKinds[w.Class]
	if !ok {
		return d
	}
	d.Kind = kind
	if kind == ci.KindChoice {
		d.Choices = append([]string{}, w.Choices...)
	}
	if w.Default == nil {
		return d
	}
	if kind == ci.KindBoolean {
		var b bool
		if json.Unmarshal(w.Default.Value, &b) == nil && string(w.Default.Value) != "null" {
			v := strconv.FormatBool(b)
			d.Default = &v
		}
		return d
	}
	var s *string
	if json.Unmarshal(w.Default.Value, &s) == nil && s != nil {
		d.Default = s
	}
	return d
}

var _ ci.ParamReader = (*Adapter)(nil)
