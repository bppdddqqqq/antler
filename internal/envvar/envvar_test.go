package envvar

import "testing"

// Each variable has one spelling. A set one wins even when empty -- that is
// how a test, or a person, switches a setting off -- and an unset one is
// absent: no other spelling stands in for it, the ATL_<NAME> one from before
// the tool was called antler included.
func TestAVariableHasOneSpelling(t *testing.T) {
	cases := []struct {
		name        string
		set         map[string]string
		want        string
		wantPresent bool
	}{
		{"set", map[string]string{"ANTLER_PROBE": "v"}, "v", true},
		{"set empty is still set", map[string]string{"ANTLER_PROBE": ""}, "", true},
		{"another spelling is not read", map[string]string{"ATL_PROBE": "old"}, "", false},
		{"neither set", map[string]string{}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unset(t, "ANTLER_PROBE")
			unset(t, "ATL_PROBE")
			for k, v := range tc.set {
				t.Setenv(k, v)
			}
			got, present := Lookup("PROBE")
			if got != tc.want || present != tc.wantPresent {
				t.Fatalf("Lookup(PROBE) = %q, %v; want %q, %v", got, present, tc.want, tc.wantPresent)
			}
			if Get("PROBE") != tc.want {
				t.Fatalf("Get(PROBE) = %q; want %q", Get("PROBE"), tc.want)
			}
		})
	}
}

func TestNameIsTheNewSpelling(t *testing.T) {
	if got := Name("CONFIG"); got != "ANTLER_CONFIG" {
		t.Fatalf("Name(CONFIG) = %q", got)
	}
}
