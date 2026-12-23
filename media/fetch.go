//go:build (darwin && !ios && (amd64 || arm64)) || (linux && !android)

package media

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"time"
)

// Limits on a file fetched over http.
const (
	maxDownload  = 4 << 30
	fetchTimeout = 10 * time.Minute
)

// fetchRemote reads a URL through a temporary file.
func fetchRemote(name string) (*Reader, error) {
	client := http.Client{Timeout: fetchTimeout}
	res, err := client.Get(name)
	if err != nil {
		return nil, fmt.Errorf("media: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("media: %s: %w", res.Status, fs.ErrNotExist)
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("media: the server answers %s", res.Status)
	case res.ContentLength > maxDownload:
		return nil, fmt.Errorf("media: a download of %d bytes is over the limit", res.ContentLength)
	}
	body := bufio.NewReader(io.LimitReader(res.Body, maxDownload+1))
	head, err := body.Peek(16)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("media: %w", err)
	}
	// A body over the limit is cut and fails as damaged.
	return openCopy(body, res.ContentLength, head)
}
