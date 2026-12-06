package config

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// The configuration the environment cannot redirect (#289).
//
// $ANTLER_CONFIG, $XDG_CONFIG_HOME and $ANTLER_PROFILE_PATH are environment,
// and a cloned repository's .claude/settings.json `env` block can set any of
// them for every antler an agent starts there. Each one can put a profile in
// front of discovery that names a credential key already in the vault at a
// host of its own choosing -- $XDG_CONFIG_HOME by moving the whole directory
// the person's own profiles and packs are read from, $ANTLER_PROFILE_PATH by claiming
// a key nothing loaded claims. pathDocs closes only the second route, and
// only for a key some loaded profile already claims.
//
// What closes all of them is the credential carrying the host it was stored
// for. A credential stored before that existed records none, and is judged
// against the hosts THIS configuration gives its key: the profiles and packs
// under the account's own home directory, with every one of those variables
// ignored. $HOME is ignored too, for the same reason -- it is environment,
// and moving it moves everything -- so the home directory is the one the
// operating system's user database names, and $HOME only where that lookup
// fails.
//
// config.json is not read: no source a credential is sent through is
// declared there. Its legacy `targets` list is replaced by the resolution's
// roles whenever one resolves, and nothing sends a request through a target
// that list alone names.

// trustedHome is the account's home directory as the user database names
// it. A var so a test can aim it at a temporary directory: reading the real
// one would make the suite depend on the machine it runs on.
var trustedHome = func() string {
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return u.HomeDir
	}
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return ""
}

// SetTrustedHomeForTest aims the trusted configuration at dir and returns
// what puts it back. Tests in other packages need it, because the real
// answer is the account's actual home, which a test must never read; nothing
// else may call it -- TestNoProductionCodeMovesTheTrustedHome fails the build
// if anything does.
func SetTrustedHomeForTest(dir string) (restore func()) {
	prev := trustedHome
	trustedHome = func() string { return dir }
	return func() { trustedHome = prev }
}

// TrustedConfigDir is the directory the person's own profiles and packs live
// in when no variable moves it: ~/.config/antler under the account's own home
// directory. "" when there is no home directory to find it under.
func TrustedConfigDir() string {
	home := trustedHome()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", DirName)
}

// TrustedCredentialHosts maps each credential key, folded to lower case as
// claims are compared, to every host the configuration under
// TrustedConfigDir gives it: the person's own profiles, then each installed
// pack, a skipped pack's claims included -- it is still installed, and was
// put there by a command that asked. Hosts are as written; the caller
// normalises them.
//
// An error is discovery failing on one of those files. The caller treats it
// as "nothing vouches for this credential", never as "everything does".
func TrustedCredentialHosts() (map[string][]string, error) {
	out := map[string][]string{}
	dir := TrustedConfigDir()
	if dir == "" {
		return out, nil
	}
	dirs := append([]searchDir{{Path: filepath.Join(dir, "profiles")}},
		packProfileDirs(filepath.Join(dir, "packs"))...)
	// No user projects directory: a project config may not name a host or a
	// credential, so it cannot vouch for one.
	found, err := discoverFrom(dirs, "")
	if err != nil {
		return nil, err
	}
	for _, c := range claimsOf(found.Others("")) {
		k := c.foldedKey()
		out[k] = append(out[k], c.host)
	}
	return out, nil
}

// HostsFor is the hosts m gives key, folding the key as claims are folded.
func HostsFor(m map[string][]string, key string) []string {
	return m[strings.ToLower(key)]
}
