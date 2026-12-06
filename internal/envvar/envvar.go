// Package envvar reads the environment variables this program is configured
// by, and is the only place one is read.
//
// Every variable is spelled ANTLER_<NAME>, and that is its only spelling. One
// helper rather than os.Getenv at each call site, so the prefix is written
// once and a message can name the variable a person has to set.
package envvar

import "os"

// Prefix is the spelling every variable is read under.
const Prefix = "ANTLER_"

// Get is $ANTLER_<name>, or "" when it is unset.
func Get(name string) string {
	v, _ := Lookup(name)
	return v
}

// Lookup is Get that also says whether the variable was set: set to empty is
// set, which is how a test or a person switches a setting off.
func Lookup(name string) (string, bool) {
	return os.LookupEnv(Prefix + name)
}

// Name is the variable's current spelling, for a message that tells a person
// which one to set.
func Name(name string) string { return Prefix + name }
