package cli

import (
	"encoding/json"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
)

// ordered is jsonorder.Object under the name and the lowercase, chaining API
// that 51 call sites in this package already use.
//
// The implementation moved out of this package (it is now pkg/jsonorder)
// when the forge adapters began building their own request bodies: the
// insertion order is what makes a payload byte-identical to Python's, and two
// copies of that mechanism is exactly one too many. This wrapper is what kept the move from touching 77
// call sites.
type ordered struct{ *jsonorder.Object }

func newOrdered() *ordered { return &ordered{jsonorder.New()} }

func (o *ordered) set(key string, v any) *ordered {
	o.Object.Set(key, v)
	return o
}

func (o *ordered) setRaw(key string, raw json.RawMessage) *ordered {
	o.Object.SetRaw(key, raw)
	return o
}

func (o *ordered) has(key string) bool { return o.Object.Has(key) }

func marshalPlain(v any) ([]byte, error) { return jsonorder.MarshalPlain(v) }

// rawFloat carries a number already formatted the way Python would print it.
type rawFloat string

func (f rawFloat) MarshalJSON() ([]byte, error) { return []byte(f), nil }
