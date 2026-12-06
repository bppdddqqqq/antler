package ci

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseRef splits "a/b/c#7" into raw "/"-separated segments and the build
// number (0 when there is no "#n"). It cannot tell where a branch name that
// itself holds slashes begins; that needs the job tree, so the caller resolves it.
func ParseRef(s string) (p JobPath, number int, err error) {
	path, num, has := strings.Cut(s, "#")
	if has {
		number, err = strconv.Atoi(num)
		if err != nil || number <= 0 {
			return nil, 0, fmt.Errorf("build number %q after # is not a positive integer", num)
		}
	}
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		if seg != "" {
			p = append(p, seg)
		}
	}
	if len(p) == 0 {
		return nil, 0, fmt.Errorf("job reference %q names no job", s)
	}
	return p, number, nil
}
