package shell

import (
	"encoding/xml"
	"net/url"
	"strings"
)

// A toast's arguments say which notification was clicked and which button:
// the prefix, then "id=..." and for a button "&action=...", query-escaped. A
// packaged application that is not running is started with them.
const toastPrefix = "notification-activation:"

const maxToastArguments = 4096

// ToastActivation says which notification of a packaged Windows application
// was clicked.
type ToastActivation struct {
	// ID is the [Notification.ID].
	ID string
	// Action is the clicked button's ID, or empty for a click on the body.
	Action string
}

// ParseToastActivation finds a notification click among a program's
// arguments. Windows starts a packaged application with one when the user
// clicks a toast of an earlier run; pass os.Args[1:]. It reports false for
// ordinary arguments.
func ParseToastActivation(args []string) (ToastActivation, bool) {
	for _, a := range args {
		rest, ok := strings.CutPrefix(a, toastPrefix)
		if !ok || len(a) > maxToastArguments {
			continue
		}
		q, err := url.ParseQuery(rest)
		if err != nil || !q.Has("id") {
			continue
		}
		return ToastActivation{ID: q.Get("id"), Action: q.Get("action")}, true
	}
	return ToastActivation{}, false
}

func toastArguments(id, action string) string {
	q := url.Values{"id": {id}}
	if action != "" {
		q.Set("action", action)
	}
	return toastPrefix + q.Encode()
}

// maxToastButtons is the number of actions a toast shows.
const maxToastButtons = 5

// toastXML is n in the toast content schema
// (https://learn.microsoft.com/windows/apps/develop/notifications/app-notifications/app-notification-schema).
func toastXML(n Notification) string {
	var b strings.Builder
	esc := func(s string) { _ = xml.EscapeText(&b, []byte(s)) }
	b.WriteString(`<toast launch="`)
	esc(toastArguments(n.ID, ""))
	b.WriteString(`"><visual><binding template="ToastGeneric"><text>`)
	esc(n.Title)
	b.WriteString(`</text>`)
	if n.Body != "" {
		b.WriteString(`<text>`)
		esc(n.Body)
		b.WriteString(`</text>`)
	}
	b.WriteString(`</binding></visual>`)
	if len(n.Actions) > 0 {
		b.WriteString(`<actions>`)
		for i, a := range n.Actions {
			if i == maxToastButtons {
				break
			}
			b.WriteString(`<action content="`)
			esc(a.Label)
			b.WriteString(`" arguments="`)
			esc(toastArguments(n.ID, a.ID))
			b.WriteString(`"/>`)
		}
		b.WriteString(`</actions>`)
	}
	b.WriteString(`</toast>`)
	return b.String()
}
