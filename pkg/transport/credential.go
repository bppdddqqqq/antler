package transport

import "strings"

// Credential is what authenticates one source.
//
// It is a struct rather than a bare token because the account an Atlassian
// Cloud Basic credential belongs to is part of the credential, not a property
// of the server: two accounts on one host are two credentials. Modelling that
// as a config field made "which account is this" a question config answered and
// the credential store could not -- see the design's D5.
//
// It lives here rather than in internal/secret so the transport can take a
// store without importing the vault: the vault's file format is this struct,
// so its field names and JSON tags must not change.
type Credential struct {
	// Token is the secret. Nothing else in this struct is one.
	Token string
	// Account is who the token authenticates as. Empty for a bare bearer
	// token, which is every Data Center credential.
	Account string
	// Kind is the scheme: bearer, basic or private-token.
	//
	// EMPTY means "decide from the source's kind", which is what every
	// credential stored before the vault existed says, and what the Fake
	// returns. That default is load-bearing: transport picks the header from the
	// target's kind unless a credential overrides it, so a credential written
	// by an older build keeps authenticating exactly as it did.
	Kind string
	// Host is the origin this credential was stored for -- "https://" and
	// the host, lowercased (see Origin) -- and the only one it is ever sent
	// to (#289). The vault records it beside the secret when `antler auth`
	// stores one, and New refuses a credential bound anywhere else before
	// anything is sent.
	//
	// EMPTY in the vault is a credential stored before the binding existed:
	// every legacy per-source item, and every vault entry an older build
	// wrote. internal/secret judges one of those from configuration the
	// environment cannot redirect (see its bind.go); New itself never
	// accepts an empty Host.
	Host string `json:",omitempty"`
}

const (
	KindBearer       = "bearer"
	KindBasic        = "basic"
	KindPrivateToken = "private-token"
)

// SecretStore is where New gets the credential for the one host a client
// sends to.
//
// Credential returns the credential stored under key FOR origin (the form
// Origin gives). An implementation returns one whose Host is origin, or an
// error. It never returns a credential bound elsewhere, and never an unbound
// one -- and if it does, New refuses it rather than trusting it, so the
// binding holds whichever store a caller wrote.
type SecretStore interface {
	Credential(key, origin string) (Credential, error)
}

// Origin is the form a host is recorded and compared in: "https://" and the
// host lowercased, without a trailing dot or the default port. Every request
// antler makes is https (this package only ever builds that scheme), so the
// scheme is constant today; it is recorded anyway, so a credential stored for
// one scheme is never read as stored for another if that ever changes.
func Origin(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "https://")
	h = strings.TrimSuffix(h, "/")
	h = strings.TrimSuffix(h, ":443")
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return ""
	}
	return "https://" + h
}
