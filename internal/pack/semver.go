package pack

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a semver 2.0.0 version. Build metadata is dropped on parse,
// because it carries no precedence: two builds of one version are the same
// version for every comparison a pack command makes.
type Version struct {
	Major, Minor, Patch int
	Pre                 []string
}

// ParseVersion reads a semver 2.0.0 string with exactly three components: no
// "v" prefix, no leading zeros, and pre-release and build identifiers that
// are non-empty runs of [0-9A-Za-z-].
func ParseVersion(s string) (Version, error) {
	notSemver := fmt.Errorf("%q is not semver (MAJOR.MINOR.PATCH, such as \"4.2.0\")", s)
	rest := s
	if i := strings.IndexByte(rest, '+'); i >= 0 {
		if !identifiers(rest[i+1:], false) {
			return Version{}, notSemver
		}
		rest = rest[:i]
	}
	var v Version
	if i := strings.IndexByte(rest, '-'); i >= 0 {
		pre := rest[i+1:]
		if !identifiers(pre, true) {
			return Version{}, notSemver
		}
		v.Pre = strings.Split(pre, ".")
		rest = rest[:i]
	}
	core := strings.Split(rest, ".")
	if len(core) != 3 {
		return Version{}, notSemver
	}
	nums := []*int{&v.Major, &v.Minor, &v.Patch}
	for i, part := range core {
		n, ok := numeric(part)
		if !ok {
			return Version{}, notSemver
		}
		*nums[i] = n
	}
	return v, nil
}

// numeric reads a semver numeric identifier: digits only, no leading zero.
func numeric(s string) (int, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// identifiers checks a dot-separated pre-release (pre true) or build list.
// A numeric pre-release identifier may not have a leading zero; a build one
// may, because the spec only orders the former.
func identifiers(s string, pre bool) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		digits := true
		for _, r := range id {
			switch {
			case r >= '0' && r <= '9':
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-':
				digits = false
			default:
				return false
			}
		}
		if pre && digits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

// Compare orders by semver precedence: -1, 0 or 1.
func (v Version) Compare(w Version) int {
	for _, d := range [][2]int{{v.Major, w.Major}, {v.Minor, w.Minor}, {v.Patch, w.Patch}} {
		if c := cmpInt(d[0], d[1]); c != 0 {
			return c
		}
	}
	// A version with a pre-release ranks below the same version without.
	switch {
	case len(v.Pre) == 0 && len(w.Pre) == 0:
		return 0
	case len(v.Pre) == 0:
		return 1
	case len(w.Pre) == 0:
		return -1
	}
	for i := 0; i < len(v.Pre) && i < len(w.Pre); i++ {
		a, b := v.Pre[i], w.Pre[i]
		an, aNum := numeric(a)
		bn, bNum := numeric(b)
		var c int
		switch {
		case aNum && bNum:
			c = cmpInt(an, bn)
		case aNum: // numeric identifiers rank below alphanumeric ones
			c = -1
		case bNum:
			c = 1
		default:
			c = strings.Compare(a, b)
		}
		if c != 0 {
			return c
		}
	}
	return cmpInt(len(v.Pre), len(w.Pre))
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// String spells v without build metadata, which parsing dropped.
func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if len(v.Pre) > 0 {
		s += "-" + strings.Join(v.Pre, ".")
	}
	return s
}
