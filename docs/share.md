# Sharing

```go
package app

import (
	"context"
	"errors"

	"recursiveai.org/go/oneplatform/share"
)

func shareLink(ctx context.Context, url string, copyLink func(string)) error {
	_, err := share.Share(ctx, share.Request{Title: "A page", URL: url})
	if errors.Is(err, share.ErrUnavailable) {
		copyLink(url)
		return nil
	}
	return err
}
```

Text, a link and files (up to 20, made with `FileFromPath` or `FileFromBytes`) go to the system's share interface on Windows and macOS. Linux and browsers return `ErrUnavailable`: offer "Copy link" or "Save as" instead.

Share needs a window of your program in front, and returns when the person has chosen or closed it, so call it off the app's goroutine with a context that can end. Windows does not always report that its sheet was closed; see `share.Canceled`.
