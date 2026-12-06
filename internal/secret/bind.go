package secret

import (
	"fmt"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// A credential is sent only to the host it was stored for (#289).
//
// Before this, which host a credential went to was whatever the loaded
// configuration said, and the loaded configuration answers to environment:
// $ANTLER_CONFIG, $XDG_CONFIG_HOME and $ANTLER_PROFILE_PATH can each put a
// profile in front of discovery that names a key already in the vault at a
// host of its own, and a cloned repository's .claude/settings.json can set
// all three for every antler an agent starts in it. Refusing those documents
// one route at a time left the others open, so the fact moved to where the
// environment cannot reach it: the vault, beside the secret, under the same
// AES-256-GCM as the token.
//
// The rule, in full:
//
//  1. A credential with a recorded host is sent to that host and nowhere
//     else. Any other host is refused by name, before a request is built.
//  2. A credential with none -- stored before this existed -- is sent to a
//     host only when the configuration the environment cannot redirect
//     (config.TrustedCredentialHosts: the profiles and packs in the account's
//     own config directory) gives its key that host. A vault entry is then
//     bound to it, so the next use is rule 1. A legacy per-source item is
//     judged the same way on every use and never written: copying it into the
//     vault is `antler auth migrate`'s, which the person runs.
//  3. Anything else is refused, naming the key and both hosts, and saying how
//     to store the credential for the host asked for: `antler auth setup` or
//     `antler auth add`, which prompt at a terminal and record the host they
//     store for.
//
// Rule 2 is what keeps an ordinary install working with no step taken: its
// configuration IS the configuration the environment cannot redirect, so
// every credential it uses binds, silently, on first use.

// bindWait is how long a bind waits for another process's write.
const bindWait = 200 * time.Millisecond

// unboundJudge is a store that can decide where a credential with no
// recorded host may go. The vault is one; the Fake and a caller's own Getter
// are not, and a credential from one of those is unbound exactly as every
// credential was before #289. TestTheStoreEveryCommandOpensJudgesUnbound
// pins that secret.Open's answer is one, so the production path cannot fall
// back to that.
type unboundJudge interface {
	judgeUnbound(service string, c transport.Credential, origin string) error
}

// CheckHost is the one place a credential is matched to the host a request
// is for. Credentials calls it between reading the credential and handing it
// to transport.New, so a refusal sends nothing. It never formats the token.
func CheckHost(g Getter, service string, c transport.Credential, host string) error {
	return checkOrigin(g, service, c, transport.Origin(host))
}

// checkOrigin is CheckHost for a host already normalised to want. It does not
// normalise again: Origin is not idempotent on every host ("h.example:443."
// gives "https://h.example:443", and that gives "https://h.example"), so a
// second pass would compare a credential against a host other than the one
// the request is for. Credentials calls this with the origin transport.New asked
// for, so the comparison is the one CheckHost made on the raw host.
func checkOrigin(g Getter, service string, c transport.Credential, want string) error {
	if c.Host != "" {
		if c.Host == want {
			return nil
		}
		return fmt.Errorf("credential %q is bound to %s, the host it was stored for, and this request is for %s; "+
			"nothing was sent. A credential is only ever sent to the host it was stored for.\n"+
			"  if %s is right, store a credential for it:  antler auth add %s",
			service, c.Host, want, want, service)
	}
	if j, ok := g.(unboundJudge); ok {
		return j.judgeUnbound(service, c, want)
	}
	return nil
}

// trustedFunc answers the hosts the unredirectable configuration gives each
// credential key, folded as config folds them.
type trustedFunc func() (map[string][]string, error)

// trustedHosts is the origins t gives service, and whether it could be read.
func (v *vault) trustedHosts(service string) ([]string, error) {
	v.trustOnce.Do(func() {
		if v.trust == nil {
			v.trustMap = map[string][]string{}
			return
		}
		v.trustMap, v.trustErr = v.trust()
	})
	if v.trustErr != nil {
		return nil, v.trustErr
	}
	var out []string
	for _, h := range config.HostsFor(v.trustMap, service) {
		if o := transport.Origin(h); o != "" {
			out = append(out, o)
		}
	}
	return out, nil
}

// Inherits says whether a credential for service stored before #289 may be
// sent to host: whether the configuration the environment cannot redirect
// gives the key that host. `antler auth migrate` records a host only when it
// does, and `antler auth setup` keeps an unbound credential only when it does.
func (v *vault) Inherits(service, host string) bool {
	hosts, err := v.trustedHosts(service)
	if err != nil {
		return false
	}
	want := transport.Origin(host)
	for _, h := range hosts {
		if h == want {
			return true
		}
	}
	return false
}

func (v *vault) judgeUnbound(service string, c transport.Credential, origin string) error {
	hosts, err := v.trustedHosts(service)
	if err != nil {
		return fmt.Errorf("credential %q records no host, and the configuration in %s that would vouch for one "+
			"could not be read (%v); nothing was sent.\n"+
			"  store it for %s with:  antler auth setup   (or antler auth add %s)",
			service, shownTrustedDir(), err, origin, service)
	}
	for _, h := range hosts {
		if h == origin {
			// Bookkeeping: a bind that fails is tried again on the next use,
			// and never fails the read it rides on.
			_ = v.bind(service, c, origin)
			return nil
		}
	}
	gives := "gives it no host at all"
	if len(hosts) > 0 {
		gives = "gives it only " + strings.Join(hosts, ", ")
	}
	return fmt.Errorf("credential %q records no host -- it was stored before antler recorded one -- and the "+
		"configuration in %s %s, not %s; nothing was sent. A host named only through $ANTLER_CONFIG, "+
		"$XDG_CONFIG_HOME or $ANTLER_PROFILE_PATH cannot inherit a stored credential.\n"+
		"  if %s is right, re-run setup to store the credential for it:  antler auth setup   (or antler auth add %s)",
		service, shownTrustedDir(), gives, origin, origin, service)
}

// shownTrustedDir is the trusted directory as a message names it.
func shownTrustedDir() string {
	if d := config.TrustedConfigDir(); d != "" {
		return config.ShowValue(d)
	}
	return "your home directory"
}

// bind records origin on the vault entry for service, when that entry is
// still the unbound credential c. A legacy item is never written here: that
// copy is `antler auth migrate`'s. Re-read under the vault's lock rather than
// trusting the caller's copy, so an entry replaced since -- by `antler auth
// add` in another process -- keeps what was put there. The lock is waited on
// only briefly: this rides on a read, and a bind not made now is made on the
// next use.
func (v *vault) bind(service string, c transport.Credential, origin string) error {
	unlock, err := v.lock(bindWait)
	if err != nil {
		return err
	}
	defer unlock()
	creds, err := v.load()
	if err != nil {
		return err
	}
	cur, ok := creds[service]
	if !ok || cur.Host != "" || cur.Token != c.Token {
		return nil
	}
	cur.Host = origin
	creds[service] = cur
	return v.save(creds)
}
