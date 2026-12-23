package network_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/network"
)

func TestRedirects(t *testing.T) {
	var auth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { auth = r.Header.Get("Authorization") }))
	defer other.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) }))
	defer secure.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer first.Close()

	req, _ := http.NewRequest("POST", first.URL, strings.NewReader("x"))
	req.Header.Set("Authorization", "Bearer t")
	res, err := network.NewClient(network.Options{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if auth != "" {
		t.Fatalf("credentials went to another host: %q", auth)
	}
	c := network.NewClient(network.Options{})
	c.Transport = secure.Client().Transport
	if _, err := c.Get(secure.URL); !errors.Is(err, network.ErrInsecureRedirect) {
		t.Fatalf("https to http: %v", err)
	}
}
