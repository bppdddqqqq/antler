package envvar

import (
	"os"
	"testing"
)

// unset removes a variable for the rest of the test and puts it back after.
// t.Setenv can only set, and an empty value is not the same as an absent one
// here -- which is the whole point of Lookup.
func unset(t *testing.T, key string) {
	t.Helper()
	old, had := os.LookupEnv(key)
	t.Setenv(key, "") // registers the restore, and refuses a parallel test
	os.Unsetenv(key)
	t.Cleanup(func() {
		if had {
			os.Setenv(key, old)
		}
	})
}
