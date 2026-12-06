package secret

import "github.com/bppdddqqqq/antler/pkg/transport"

// Credentials is the command line's transport.SecretStore over a Getter: Get,
// then CheckHost's check (checkOrigin, on the origin as given) -- a recorded host matched, or the vault judging an unbound
// credential and binding it -- and then the returned copy carries origin as
// its Host.
//
// The judgement stays here, on the command line's side of the transport,
// because its unbound rule ("the configuration in the account's own config
// directory vouches for it") is a desktop fact the transport cannot know.
// transport.New checks the answer again and refuses anything not bound to the
// host it sends to, so a store that skipped this is refused there, not
// trusted; on this path that second check never fires, because CheckHost has
// already refused a mismatch in the words that name `antler auth`.
//
// A store that cannot judge (Fake, and the test stores built on it) passes
// an unbound credential through CheckHost exactly as before #289's transport
// check, and is stamped with origin here. TestTheStoreEveryCommandGetsJudges
// is what keeps production from being one of those.
func Credentials(g Getter) transport.SecretStore { return credentials{g} }

type credentials struct{ g Getter }

func (c credentials) Credential(key, origin string) (transport.Credential, error) {
	// The wrapped value's own Get, so a test store that overrides Get on an
	// embedded Fake is asked, not the Fake underneath it.
	cred, err := c.g.Get(key)
	if err != nil {
		return transport.Credential{}, err
	}
	// checkOrigin, not CheckHost: origin is already transport.Origin(target host),
	// and normalising it a second time can change it (see checkOrigin).
	if err := checkOrigin(c.g, key, cred, origin); err != nil {
		return transport.Credential{}, err
	}
	cred.Host = origin
	return cred, nil
}
