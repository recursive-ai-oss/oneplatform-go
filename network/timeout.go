package network

import (
	"context"
	"io"
	"net/http"
	"time"
)

// headerTimeout bounds the wait for a response's headers by cancelling the
// request, for a transport that has no timeouts of its own. Reading the body
// is not bounded.
type headerTimeout struct {
	next  http.RoundTripper
	after time.Duration
}

// errTimedOut is a net.Error that is a timeout, as the desktop transport's is.
type errTimedOut struct{}

func (errTimedOut) Error() string   { return "network: timeout awaiting response headers" }
func (errTimedOut) Timeout() bool   { return true }
func (errTimedOut) Temporary() bool { return true }

func (t headerTimeout) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	timer := time.AfterFunc(t.after, cancel)
	res, err := t.next.RoundTrip(req.WithContext(ctx))
	// A timer that can no longer be stopped has fired: the request is
	// cancelled, whatever the transport got back.
	if !timer.Stop() && req.Context().Err() == nil {
		if err == nil {
			_ = res.Body.Close()
		}
		return nil, errTimedOut{}
	}
	if err != nil {
		cancel()
		return nil, err
	}
	// The context must last as long as the body is read.
	res.Body = cancelBody{res.Body, cancel}
	return res, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}
