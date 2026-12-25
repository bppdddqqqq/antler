// Package web is the little of net/http that pkg/ needs, in two builds.
//
// Ordinarily every name here is net/http's own, by alias, so nothing differs
// from using that package and its connections, TLS included.
//
// A program built with the tag antler_carried makes every connection itself,
// through transport.Options.RoundTripper. There net/http is not linked, and
// with it goes the whole of Go's TLS: the program holds no encryption that it
// does not use. A small client stands in, which knows redirects and nothing
// about connecting; without a RoundTripper it refuses to send.
package web

// The statuses pkg/ names.
const (
	StatusOK                 = 200
	StatusMovedPermanently   = 301
	StatusFound              = 302
	StatusSeeOther           = 303
	StatusTemporaryRedirect  = 307
	StatusPermanentRedirect  = 308
	StatusUnauthorized       = 401
	StatusForbidden          = 403
	StatusNotFound           = 404
	StatusTooManyRequests    = 429
	StatusBadGateway         = 502
	StatusServiceUnavailable = 503
	StatusGatewayTimeout     = 504

	MethodGet  = "GET"
	MethodHead = "HEAD"
)
