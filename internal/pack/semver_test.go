package pack

import "testing"

func TestParseVersion(t *testing.T) {
	accepted := map[string]Version{
		"4.2.0":         {Major: 4, Minor: 2},
		"0.1.0":         {Minor: 1},
		"1.0.0-rc.1":    {Major: 1, Pre: []string{"rc", "1"}},
		"1.0.0+build.5": {Major: 1},
	}
	for in, want := range accepted {
		got, err := ParseVersion(in)
		if err != nil {
			t.Errorf("ParseVersion(%q): %v", in, err)
			continue
		}
		if got.Compare(want) != 0 || len(got.Pre) != len(want.Pre) {
			t.Errorf("ParseVersion(%q) = %+v, want %+v", in, got, want)
		}
	}
	if v, _ := ParseVersion("1.0.0+build.5"); len(v.Pre) != 0 || v.String() != "1.0.0" {
		t.Errorf("build metadata should be dropped, got %+v (%s)", v, v)
	}
	if v, _ := ParseVersion("1.0.0-rc.1"); v.String() != "1.0.0-rc.1" {
		t.Errorf("String() = %q, want 1.0.0-rc.1", v)
	}

	for _, in := range []string{
		"4.2", "v4.2.0", "04.2.0", "4.2.0.1", "4.2.-1", "", "4.2.0-", "4.2.0-01",
		"4.2.0+", "4.2.0-rc..1", "4.2.0-r!c",
	} {
		if v, err := ParseVersion(in); err == nil {
			t.Errorf("ParseVersion(%q) = %+v, want a refusal", in, v)
		}
	}
}

func TestVersionPrecedence(t *testing.T) {
	chain := []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "2.0.0",
	}
	vs := make([]Version, len(chain))
	for i, s := range chain {
		v, err := ParseVersion(s)
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", s, err)
		}
		vs[i] = v
	}
	for i := range vs {
		for j := range vs {
			got := vs[i].Compare(vs[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got != want {
				t.Errorf("%s.Compare(%s) = %d, want %d", chain[i], chain[j], got, want)
			}
		}
	}

	a, _ := ParseVersion("1.0.0+build.1")
	b, _ := ParseVersion("1.0.0+build.2")
	c, _ := ParseVersion("1.0.0")
	if a.Compare(b) != 0 || a.Compare(c) != 0 {
		t.Errorf("build metadata changed precedence")
	}
}
