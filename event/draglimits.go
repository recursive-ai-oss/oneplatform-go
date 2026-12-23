package event

// The standard formats of a drag, as [DragOffer.Formats] and [DragOffer.Data]
// name them. Plain text may also carry a parameter, as in
// "text/plain;charset=utf-8".
const (
	MIMEText    = "text/plain"
	MIMEHTML    = "text/html"
	MIMEURIList = "text/uri-list"
)

// Bounds on a drag.
const (
	// MaxDragData is the most bytes a drag carries in one format, and the
	// most a drag the program starts carries in all.
	MaxDragData = 64 << 20
	// MaxDragURIs is the most entries read from a list of addresses.
	MaxDragURIs = 4096
)
