package shell

import (
	"context"
	"fmt"
	"sync"

	"recursiveai.org/go/oneplatform/dbus"
)

const (
	portalNotifyIface = "org.freedesktop.portal.Notification"
	legacyNotifyName  = "org.freedesktop.Notifications"
	legacyNotifyPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
)

// Urgency is a notification's priority.
type Urgency uint8

// Urgency levels. Normal is the zero value.
const (
	UrgencyNormal Urgency = iota
	UrgencyLow
	UrgencyHigh
	UrgencyUrgent
)

// NotificationAction is a button on a notification.
type NotificationAction struct {
	// ID is reported in the [NotificationEvent] when the button is pressed.
	ID string
	// Label is the button's text.
	Label string
}

// Notification is a message for the desktop's notification area.
type Notification struct {
	// ID names the notification. Showing a notification with the ID of one
	// already on screen replaces it; [Desktop.CloseNotification] takes it
	// away. It must not be empty.
	ID string
	// Title is the headline.
	Title string
	// Body is the text under the title; may be empty.
	Body string
	// Icon is a themed icon name such as "dialog-information".
	Icon string
	// Urgency is the priority; the zero value is [UrgencyNormal].
	Urgency Urgency
	// Actions are buttons, in order.
	Actions []NotificationAction
	// DefaultAction is the action ID reported when the user clicks the
	// notification itself; empty means clicking only dismisses it.
	DefaultAction string
}

// NotificationBackend says which service delivers notifications.
type NotificationBackend uint8

// Notification backends.
const (
	// BackendPortal is org.freedesktop.portal.Notification.
	BackendPortal NotificationBackend = iota + 1
	// BackendFreedesktop is the older org.freedesktop.Notifications server
	// used when the session has no portal.
	BackendFreedesktop
)

// String returns "Portal" or "FreedesktopNotifications".
func (b NotificationBackend) String() string {
	switch b {
	case BackendPortal:
		return "Portal"
	case BackendFreedesktop:
		return "FreedesktopNotifications"
	}
	return "unknown"
}

// CloseReason says why a notification went away (org.freedesktop.Notifications,
// NotificationClosed).
type CloseReason uint8

// Close reasons.
const (
	// CloseUndefined is any other reason.
	CloseUndefined CloseReason = iota
	// CloseExpired means the timeout ran out.
	CloseExpired
	// CloseDismissed means the user closed it.
	CloseDismissed
	// CloseRequested means the application closed it.
	CloseRequested
)

// NotificationEvent is something the user did with a notification.
type NotificationEvent struct {
	// ID is the [Notification.ID].
	ID string
	// Action is the action ID pressed, or the default action; empty for a
	// close event.
	Action string
	// Closed is true when the notification went away without an action;
	// Reason then says why. The portal does not report closing.
	Closed bool
	// Reason is the close reason when Closed.
	Reason CloseReason
}

type notifier struct {
	d       *Desktop
	backend NotificationBackend
	app     string
	events  *queue[NotificationEvent]

	mu    sync.Mutex
	ids   map[string]uint32 // legacy: our id to the server's
	names map[uint32]string
	defA  map[string]string // legacy: notification id to its default action
	subs  []*dbus.Subscription
}

// NotificationBackend returns which service notifications use on this
// session, probing the portal on first use. appName is only used by the
// freedesktop backend as the application name. It is the same answer for the
// life of the Desktop.
func (d *Desktop) NotificationBackend(ctx context.Context, appName string) (NotificationBackend, error) {
	n, err := d.notifierFor(ctx, appName)
	if err != nil {
		return 0, err
	}
	return n.backend, nil
}

func (d *Desktop) notifierFor(ctx context.Context, appName string) (*notifier, error) {
	d.mu.Lock()
	n := d.notifier
	d.mu.Unlock()
	if n != nil {
		return n, nil
	}
	n = &notifier{d: d, app: appName, events: newQueue[NotificationEvent](), ids: map[string]uint32{}, names: map[uint32]string{}, defA: map[string]string{}}
	d.conn.RegisterPortalApp(ctx)
	// A portal without the Notification interface answers the version
	// property with an error; a session without a portal has no owner.
	_, err := d.conn.Object(portalService, portalPath).Call(ctx, "org.freedesktop.DBus.Properties.Get", portalNotifyIface, "version")
	if err == nil {
		n.backend = BackendPortal
		sub, err := d.conn.Subscribe(ctx, dbus.MatchRule{Interface: portalNotifyIface, Member: "ActionInvoked", Path: portalPath}, func(m *dbus.Message) {
			var id, action string
			var parameter []dbus.Variant
			if m.Store(&id, &action, &parameter) == nil {
				n.events.push(NotificationEvent{ID: id, Action: action})
			}
		})
		if err != nil {
			return nil, err
		}
		n.subs = append(n.subs, sub)
	} else if missingService(err) || isPropertyMissing(err) {
		has, herr := d.conn.NameHasOwner(ctx, legacyNotifyName)
		if herr != nil || !has {
			if _, aerr := d.conn.Object("org.freedesktop.DBus", "/org/freedesktop/DBus").Call(ctx, "org.freedesktop.DBus.StartServiceByName", legacyNotifyName, uint32(0)); aerr != nil {
				return nil, &UnavailableError{Service: "Notifications",
					Requirement: "a notification service: org.freedesktop.portal.Notification or " + legacyNotifyName + " on the session bus", Err: err}
			}
		}
		n.backend = BackendFreedesktop
		for _, member := range []string{"ActionInvoked", "NotificationClosed"} {
			member := member
			sub, err := d.conn.Subscribe(ctx, dbus.MatchRule{Interface: legacyNotifyName, Member: member, Path: legacyNotifyPath}, func(m *dbus.Message) { n.legacySignal(member, m) })
			if err != nil {
				return nil, err
			}
			n.subs = append(n.subs, sub)
		}
	} else {
		return nil, err
	}
	d.mu.Lock()
	if d.notifier != nil {
		old := d.notifier
		d.mu.Unlock()
		n.stop(ctx)
		return old, nil
	}
	d.notifier = n
	d.mu.Unlock()
	d.onClose(func() { n.stop(context.Background()) })
	return n, nil
}

func isPropertyMissing(err error) bool {
	var e *dbus.Error
	return asDBusError(err, &e) && e.Name == dbus.ErrNameUnknownProperty
}

func (n *notifier) stop(ctx context.Context) {
	for _, s := range n.subs {
		s.Close(ctx)
	}
	n.events.close()
}

func (n *notifier) legacySignal(member string, m *dbus.Message) {
	switch member {
	case "ActionInvoked":
		var id uint32
		var key string
		if m.Store(&id, &key) != nil {
			return
		}
		n.mu.Lock()
		name, ok := n.names[id]
		def := n.defA[name]
		n.mu.Unlock()
		if !ok {
			return
		}
		if key == "default" {
			key = def
		}
		n.events.push(NotificationEvent{ID: name, Action: key})
	case "NotificationClosed":
		var id, reason uint32
		if m.Store(&id, &reason) != nil {
			return
		}
		n.mu.Lock()
		name, ok := n.names[id]
		n.mu.Unlock()
		if ok {
			// Reason 2 (dismissed) follows ActionInvoked when the user acted, so
			// the action event is already queued ahead of this close.
			n.events.push(NotificationEvent{ID: name, Closed: true, Reason: CloseReason(min(reason, 3))})
		}
	}
}

// Notify shows or replaces a notification. The first call probes the
// session's services and fails with an [*UnavailableError] when it has none.
func (d *Desktop) Notify(ctx context.Context, n Notification) error {
	if n.ID == "" {
		return fmt.Errorf("shell: notification needs an ID")
	}
	nf, err := d.notifierFor(ctx, "")
	if err != nil {
		return err
	}
	return nf.show(ctx, n)
}

// NotifyAs is like [Desktop.Notify] but names the application for the
// freedesktop backend, which shows it beside the title.
func (d *Desktop) NotifyAs(ctx context.Context, appName string, n Notification) error {
	if n.ID == "" {
		return fmt.Errorf("shell: notification needs an ID")
	}
	nf, err := d.notifierFor(ctx, appName)
	if err != nil {
		return err
	}
	return nf.show(ctx, n)
}

func (n *notifier) show(ctx context.Context, x Notification) error {
	if n.backend == BackendPortal {
		return n.showPortal(ctx, x)
	}
	return n.showLegacy(ctx, x)
}

type portalButton = map[string]dbus.Variant

func (n *notifier) showPortal(ctx context.Context, x Notification) error {
	props := map[string]dbus.Variant{"title": sv(x.Title)}
	if x.Body != "" {
		props["body"] = sv(x.Body)
	}
	if x.Icon != "" {
		props["icon"] = dbus.Variant{Sig: "(sv)", Value: dbus.Struct{"themed", dbus.Variant{Sig: "as", Value: []string{x.Icon}}}}
	}
	props["priority"] = sv([...]string{"normal", "low", "high", "urgent"}[x.Urgency&3])
	if x.DefaultAction != "" {
		props["default-action"] = sv(x.DefaultAction)
	}
	if len(x.Actions) > 0 {
		bs := make([]portalButton, len(x.Actions))
		for i, a := range x.Actions {
			bs[i] = portalButton{"label": sv(a.Label), "action": sv(a.ID)}
		}
		props["buttons"] = dbus.Variant{Sig: "aa{sv}", Value: bs}
	}
	_, err := n.d.conn.Call(ctx, dbus.NewMethodCall(portalService, portalPath, portalNotifyIface, "AddNotification", x.ID, props))
	return unavailable(err, portalNotifyIface, portalService, "a notification portal")
}

func (n *notifier) showLegacy(ctx context.Context, x Notification) error {
	n.mu.Lock()
	replaces := n.ids[x.ID]
	n.defA[x.ID] = x.DefaultAction
	n.mu.Unlock()
	actions := []string{}
	if x.DefaultAction != "" {
		actions = append(actions, "default", "")
	}
	for _, a := range x.Actions {
		actions = append(actions, a.ID, a.Label)
	}
	// Urgency hint: 0 low, 1 normal, 2 critical (Desktop Notifications
	// Specification, Hints). High has no level of its own and stays normal.
	urg := [...]byte{1, 0, 1, 2}[x.Urgency&3]
	hints := map[string]dbus.Variant{"urgency": {Sig: "y", Value: urg}}
	reply, err := n.d.conn.Call(ctx, dbus.NewMethodCall(legacyNotifyName, legacyNotifyPath, legacyNotifyName, "Notify",
		n.app, replaces, x.Icon, x.Title, x.Body, actions, hints, int32(-1)))
	if err != nil {
		return err
	}
	var id uint32
	if err := reply.Store(&id); err != nil {
		return err
	}
	n.mu.Lock()
	n.ids[x.ID] = id
	n.names[id] = x.ID
	n.mu.Unlock()
	return nil
}

// CloseNotification takes a notification off the screen. Closing one that is
// not showing is not an error.
func (d *Desktop) CloseNotification(ctx context.Context, id string) error {
	nf, err := d.notifierFor(ctx, "")
	if err != nil {
		return err
	}
	if nf.backend == BackendPortal {
		_, err := d.conn.Call(ctx, dbus.NewMethodCall(portalService, portalPath, portalNotifyIface, "RemoveNotification", id))
		return err
	}
	nf.mu.Lock()
	sid, ok := nf.ids[id]
	nf.mu.Unlock()
	if !ok {
		return nil
	}
	_, err = d.conn.Call(ctx, dbus.NewMethodCall(legacyNotifyName, legacyNotifyPath, legacyNotifyName, "CloseNotification", sid))
	return err
}

// NotificationEvents returns the channel of what users do with this
// program's notifications. It is closed when d closes. The first call probes
// the session's services as [Desktop.NotificationBackend] does and fails the
// same way.
func (d *Desktop) NotificationEvents(ctx context.Context) (<-chan NotificationEvent, error) {
	nf, err := d.notifierFor(ctx, "")
	if err != nil {
		return nil, err
	}
	return nf.events.out, nil
}

// Capabilities lists what the freedesktop notification server supports, such
// as "actions", "body" and "persistence" (Desktop Notifications
// Specification, GetCapabilities). The portal has no equivalent, so with the
// portal backend it returns nil.
func (d *Desktop) Capabilities(ctx context.Context) ([]string, error) {
	nf, err := d.notifierFor(ctx, "")
	if err != nil {
		return nil, err
	}
	if nf.backend != BackendFreedesktop {
		return nil, nil
	}
	reply, err := d.conn.Call(ctx, dbus.NewMethodCall(legacyNotifyName, legacyNotifyPath, legacyNotifyName, "GetCapabilities"))
	if err != nil {
		return nil, err
	}
	var caps []string
	return caps, reply.Store(&caps)
}
