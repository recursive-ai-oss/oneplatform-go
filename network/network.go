// Package network builds HTTP clients whose redirect handling is the same on
// every system. It is a thin layer over net/http: the client it returns is an
// ordinary [http.Client] and uses the system's proxy settings and certificate
// store as net/http does.
package network

import (
	"errors"
	"net/http"
	"time"
)

// Defaults of [NewClient].
const (
	DefaultMaxRedirects = 10
	DefaultTimeout      = 100 * time.Second
)

// Options configures [NewClient]. The zero value is the default client.
type Options struct {
	// NoRedirect returns redirect answers to the caller instead of following
	// them.
	NoRedirect bool
	// MaxRedirects is how many redirects one request follows; 0 means
	// [DefaultMaxRedirects]. Past the limit the last redirect answer is
	// returned. It has no effect in a browser: a page cannot see redirects.
	MaxRedirects int
	// Timeout bounds how long a connection may take to open and how long the
	// server may take to start answering; 0 means [DefaultTimeout]. It does
	// not bound reading a long body: use the request's context for that.
	Timeout time.Duration
}

// NewClient returns a client that follows redirects as browsers do (301, 302
// and 303 turn a POST into a GET; 307 and 308 repeat the method and body),
// never follows one from https to http, does not carry Authorization or Cookie
// to another host and keeps no cookies. It may be used by any number of
// goroutines; keep one and reuse it.
//
// In a browser (GOOS=js) requests go through the page's fetch. A page cannot
// see redirects: fetch follows them itself, so MaxRedirects has no effect (the
// browser's own limit applies), neither does the https to http rule, and with
// NoRedirect a redirect answer is an error instead of being returned. Cookies
// and credentials are the browser's to manage. Timeout bounds the wait for the
// response headers there too, counted from the start of the request, so it
// includes sending the body.
func NewClient(o Options) *http.Client {
	if o.MaxRedirects <= 0 {
		o.MaxRedirects = DefaultMaxRedirects
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	return &http.Client{Transport: transport(o), CheckRedirect: func(req *http.Request, via []*http.Request) error {
		switch {
		case o.NoRedirect, len(via) > o.MaxRedirects:
			return http.ErrUseLastResponse
		case via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http":
			return ErrInsecureRedirect
		}
		// net/http forwards credentials to subdomains; another host is another host.
		if req.URL.Host != via[0].URL.Host {
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
		}
		return nil
	}}
}

// ErrInsecureRedirect is returned, wrapped in a *url.Error, when an https
// server redirects to http.
var ErrInsecureRedirect = errors.New("network: refused a redirect from https to http")
