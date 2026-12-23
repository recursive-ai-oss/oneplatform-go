//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// UNNotificationDefaultActionIdentifier and the dismiss action
// (UNNotificationResponse.h).
const (
	defaultActionID = "com.apple.UNNotificationDefaultActionIdentifier"
	dismissActionID = "com.apple.UNNotificationDismissActionIdentifier"
)

const maxNotes = 1024

// noteState is what a desktop remembers about its notifications. Main thread
// only.
type noteState struct {
	center     ns.ID
	defaults   map[string]string // notification ID to its default action
	categories map[string]ns.ID  // category ID to UNNotificationCategory
	hidden     map[string]bool   // IDs not to present while in front
}

// The one delegate of the notification center and the desktop it reports to.
// Main thread only.
var (
	noteDelegate ns.ID
	noteDesktop  *macDesktop
)

// bundled reports whether the program runs from an application bundle; the
// notification center raises an exception, which would end the process, for
// one that does not.
func bundled() bool {
	b := ns.Send(ns.Class("NSBundle"), "mainBundle")
	path, err := ns.GoString(ns.Send(b, "bundlePath"), 4096)
	return err == nil && strings.HasSuffix(path, ".app") && ns.Send(b, "bundleIdentifier") != 0
}

func (d *macDesktop) center() (ns.ID, error) {
	if d.notes.center != 0 {
		return d.notes.center, nil
	}
	if !bundled() {
		return 0, macUnavailable("macOS notifications", "an application bundle (an .app folder with a bundle identifier)", nil)
	}
	if err := ns.LoadFramework("UserNotifications"); err != nil {
		return 0, macUnavailable("macOS notifications", "the UserNotifications framework", err)
	}
	if noteDelegate == 0 {
		_, err := ns.NewClass("OnePlatformNotificationDelegate", "NSObject", []string{"UNUserNotificationCenterDelegate"}, []ns.Method{
			{Sel: "userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:", Types: "v@:@@@?", Do: func(c *ns.Call) {
				if noteDesktop != nil {
					noteDesktop.response(c.Int(1))
				}
				ns.CallBlock(c.Int(2))
			}},
			{Sel: "userNotificationCenter:willPresentNotification:withCompletionHandler:", Types: "v@:@@@?", Do: func(c *ns.Call) {
				// Asked only while the program is in front.
				ns.CallBlock(c.Int(2), noteDesktop.presentation(c.Int(1)))
			}},
		})
		if err != nil {
			return 0, err
		}
		noteDelegate = ns.New("OnePlatformNotificationDelegate")
	}
	center := ns.Send(ns.Class("UNUserNotificationCenter"), "currentNotificationCenter")
	if center == 0 {
		return 0, macUnavailable("macOS notifications", "the notification center", nil)
	}
	noteDesktop = d
	ns.Send(center, "setDelegate:", noteDelegate)
	d.notes = noteState{center: ns.Retain(center), defaults: map[string]string{}, categories: map[string]ns.ID{}, hidden: map[string]bool{}}
	return center, nil
}

func (d *macDesktop) closeNotes() {
	if noteDesktop == d {
		if d.notes.center != 0 {
			ns.Send(d.notes.center, "setDelegate:", 0)
		}
		noteDesktop = nil
	}
}

func (d *macDesktop) response(r ns.ID) {
	id, err1 := ns.GoString(ns.Send(ns.Send(ns.Send(r, "notification"), "request"), "identifier"), 4096)
	action, err2 := ns.GoString(ns.Send(r, "actionIdentifier"), 4096)
	if err1 != nil || err2 != nil || id == "" {
		return
	}
	switch action {
	case dismissActionID:
		d.noteEvents.push(NotificationEvent{ID: id, Closed: true, Reason: CloseDismissed})
	case defaultActionID:
		if def := d.notes.defaults[id]; def != "" {
			d.noteEvents.push(NotificationEvent{ID: id, Action: def})
		}
	default:
		d.noteEvents.push(NotificationEvent{ID: id, Action: action})
	}
}

// presentation is how to present a UNNotification that arrives while the
// program is in front: UNNotificationPresentationOptions sound, list and
// banner, or none of them for one that asked to stay out of sight.
func (d *macDesktop) presentation(note ns.ID) uintptr {
	if d != nil {
		id, err := ns.GoString(ns.Send(ns.Send(note, "request"), "identifier"), 4096)
		if err == nil && d.notes.hidden[id] {
			return 0
		}
	}
	return 1<<1 | 1<<3 | 1<<4
}

// category registers the set of buttons and returns its identifier.
func (d *macDesktop) category(actions []NotificationAction) string {
	h := sha256.New()
	for _, a := range actions {
		fmt.Fprintf(h, "%q %q;", a.ID, a.Label)
	}
	name := "oneplatform-" + hex.EncodeToString(h.Sum(nil)[:8])
	if d.notes.categories[name] != 0 || len(d.notes.categories) >= maxNotes {
		return name
	}
	var buttons []ns.ID
	for _, a := range actions {
		buttons = append(buttons, ns.Send(ns.Class("UNNotificationAction"), "actionWithIdentifier:title:options:",
			ns.String(a.ID), ns.String(a.Label), 0))
	}
	// UNNotificationCategoryOptionCustomDismissAction reports dismissals.
	c := ns.Send(ns.Class("UNNotificationCategory"), "categoryWithIdentifier:actions:intentIdentifiers:options:",
		ns.String(name), ns.Array(buttons...), ns.Array(), 1)
	d.notes.categories[name] = ns.Retain(c)
	var all []ns.ID
	for _, c := range d.notes.categories {
		all = append(all, c)
	}
	ns.Send(d.notes.center, "setNotificationCategories:", ns.Send(ns.Class("NSSet"), "setWithArray:", ns.Array(all...)))
	return name
}

// await waits for a completion block, dispatching events meanwhile when on
// the main thread, where the permission prompt's answer may need them.
func await(ctx context.Context, c ns.Capture) (a, b uintptr, err error) {
	var idle func()
	if ns.IsMainThread() {
		idle = turnLoop
	}
	return c.Wait(ctx, idle)
}

func errorText(e ns.ID) string {
	s, _ := ns.GoString(ns.Send(e, "localizedDescription"), 1024)
	return s
}

// Notify shows a notification through the user notification center; one with
// the ID of a notification already shown replaces it. The program must run
// from an application bundle. The first call may make the system ask the user
// for permission, which the call waits for (bounded by ctx); without it the
// error is a [*NotificationsDisabledError]. [Notification.Actions] are its
// buttons; a press, a click ([Notification.DefaultAction]) and a dismissal of
// one with buttons arrive on [macDesktop.NotificationEvents] while the program
// pumps events. The banner carries the program's own icon:
// [Notification.Icon] is not used.
func (d *macDesktop) Notify(ctx context.Context, n Notification) error {
	if n.ID == "" {
		return fmt.Errorf("%w: a notification needs an ID", ErrInvalidID)
	}
	var (
		failed       error
		asked, added ns.Capture
	)
	run := func(fn func()) error {
		err := d.do(ctx, fn)
		if err == nil {
			err = failed
		}
		return err
	}
	if err := run(func() {
		var center ns.ID
		if center, failed = d.center(); failed != nil {
			return
		}
		if asked, failed = ns.NewCapture(true); failed != nil {
			return
		}
		// Badge, sound and alert.
		ns.Send(center, "requestAuthorizationWithOptions:completionHandler:", 1|2|4, asked.Block())
	}); err != nil {
		return err
	}
	granted, failure, err := await(ctx, asked)
	if err != nil {
		return err
	}
	if failure != 0 {
		ns.Release(failure)
	}
	if granted == 0 {
		return &NotificationsDisabledError{Setting: "DisabledForApplication"}
	}
	if err := run(func() {
		if added, failed = ns.NewErrorCapture(); failed != nil {
			return
		}
		content := ns.New("UNMutableNotificationContent")
		defer ns.Release(content)
		ns.Send(content, "setTitle:", ns.String(n.Title))
		ns.Send(content, "setBody:", ns.String(n.Body))
		if len(n.Actions) > 0 {
			ns.Send(content, "setCategoryIdentifier:", ns.String(d.category(n.Actions)))
		}
		// UNNotificationInterruptionLevel: passive, active, time sensitive.
		level := uintptr(1)
		switch n.Urgency {
		case UrgencyLow:
			level = 0
		case UrgencyHigh, UrgencyUrgent:
			level = 2
		}
		ns.Send(content, "setInterruptionLevel:", level)
		if len(d.notes.defaults) >= maxNotes {
			clear(d.notes.defaults)
		}
		if len(d.notes.hidden) >= maxNotes {
			clear(d.notes.hidden)
		}
		if n.HideInFront {
			d.notes.hidden[n.ID] = true
		} else {
			delete(d.notes.hidden, n.ID)
		}
		d.notes.defaults[n.ID] = n.DefaultAction
		req := ns.Send(ns.Class("UNNotificationRequest"), "requestWithIdentifier:content:trigger:", ns.String(n.ID), content, 0)
		ns.Send(d.notes.center, "addNotificationRequest:withCompletionHandler:", req, added.Block())
	}); err != nil {
		return err
	}
	refused, _, err := await(ctx, added)
	if err != nil {
		return err
	}
	if refused != 0 {
		defer ns.Release(refused)
		return macUnavailable("macOS notifications", errorText(refused), errors.New(errorText(refused)))
	}
	return nil
}

// CloseNotification takes a notification off the screen and out of
// Notification Center.
func (d *macDesktop) CloseNotification(ctx context.Context, id string) error {
	var failed error
	err := d.do(ctx, func() {
		var center ns.ID
		if center, failed = d.center(); failed != nil {
			return
		}
		ids := ns.Array(ns.String(id))
		ns.Send(center, "removePendingNotificationRequestsWithIdentifiers:", ids)
		ns.Send(center, "removeDeliveredNotificationsWithIdentifiers:", ids)
		delete(d.notes.defaults, id)
		delete(d.notes.hidden, id)
	})
	if err == nil {
		err = failed
	}
	return err
}

// NotificationEvents returns the channel of what the user does with the
// program's notifications.
func (d *macDesktop) NotificationEvents() <-chan NotificationEvent { return d.noteEvents.out }
