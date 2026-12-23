package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHeaderTimeout(t *testing.T) {
	// A server that never answers: the transport returns when cancelled.
	hangs := tripper(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	client := &http.Client{Transport: headerTimeout{hangs, 20 * time.Millisecond}}
	_, err := client.Get("http://example.invalid/")
	var ue *url.Error
	if !errors.As(err, &ue) || !ue.Timeout() {
		t.Errorf("a request nobody answers: %v", err)
	}

	// The caller's own cancellation is not reported as this timeout.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://example.invalid/", nil)
	if _, err := (headerTimeout{hangs, time.Hour}).RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled by the caller: %v", err)
	}

	// A body read after the timeout has passed is not cut off.
	var sent context.Context
	answers := tripper(func(r *http.Request) (*http.Response, error) {
		sent = r.Context()
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("body"))}, nil
	})
	req, _ = http.NewRequest("GET", "http://example.invalid/", nil)
	res, err := headerTimeout{answers, 20 * time.Millisecond}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if sent.Err() != nil {
		t.Error("the request was cancelled after its headers")
	}
	if b, err := io.ReadAll(res.Body); err != nil || string(b) != "body" {
		t.Errorf("body %q %v", b, err)
	}
	_ = res.Body.Close()
	if sent.Err() == nil {
		t.Error("closing the body did not end the request's context")
	}
}
