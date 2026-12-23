package network

import "net/http"

// A transport that dials cannot work in a page; one with no dialer of its own
// sends requests through fetch.
func transport(o Options) http.RoundTripper {
	var t http.RoundTripper = &http.Transport{}
	if o.NoRedirect {
		t = refuseRedirects{t}
	}
	return headerTimeout{t, o.Timeout}
}

// refuseRedirects fails a request that is redirected: fetch cannot hand the
// redirect answer to the program, and following it is what was ruled out
// (https://fetch.spec.whatwg.org/#concept-request-redirect-mode).
type refuseRedirects struct{ next http.RoundTripper }

func (r refuseRedirects) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	// net/http reads this header as the fetch option of the same name.
	req.Header.Set("js.fetch:redirect", "error")
	return r.next.RoundTrip(req)
}
