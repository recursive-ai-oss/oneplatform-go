package secret

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

// Names and interfaces of the Secret Service API (freedesktop.org Secret
// Service API 0.2, "D-Bus API").
const (
	svcName    = "org.freedesktop.secrets"
	svcPath    = dbus.ObjectPath("/org/freedesktop/secrets")
	svcIface   = "org.freedesktop.Secret.Service"
	collIface  = "org.freedesktop.Secret.Collection"
	itemIface  = "org.freedesktop.Secret.Item"
	promptIfc  = "org.freedesktop.Secret.Prompt"
	sessIface  = "org.freedesktop.Secret.Session"
	propsIface = "org.freedesktop.DBus.Properties"

	itemLabelProp = "org.freedesktop.Secret.Item.Label"
	itemAttrsProp = "org.freedesktop.Secret.Item.Attributes"
	collLabelProp = "org.freedesktop.Secret.Collection.Label"

	noPrompt = dbus.ObjectPath("/") // the service's "nothing to prompt" value

	// maxItems bounds how many items one search may return, so a hostile or broken service cannot
	// make the client allocate without limit.
	maxItems = 4096
)

// Item describes a stored secret without its value.
type Item struct {
	// Path is the item's object path on the service.
	Path dbus.ObjectPath
	// Label is the human-readable name.
	Label string
	// Attributes are the lookup attributes the item was stored with.
	Attributes map[string]string
	// Locked reports whether the item's collection was locked when the item was listed.
	Locked bool
}

// Secret is a stored value.
type Secret struct {
	// Value is the secret's bytes.
	Value []byte
	// ContentType is the MIME type the secret was stored with, "text/plain" by default.
	ContentType string
}

type wireSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// Option configures [Open].
type Option func(*config)

type config struct {
	conn   *dbus.Conn
	parent Parent
}

// WithConn makes the client use an existing session bus connection, which
// [Client.Close] leaves open. By default [Open] dials the session bus itself.
func WithConn(c *dbus.Conn) Option { return func(o *config) { o.conn = c } }

// Parent is the window the service's prompt belongs to. A
// *oneplatform.Window is one.
type Parent interface {
	// PortalParent returns "x11:" and the window id in hexadecimal,
	// "wayland:" and an exported handle, or "" for none: the window-id of
	// Prompt in the Secret Service API.
	PortalParent() string
}

// WithParent names the window the service's unlock prompt should be attached
// to; it is asked for its handle each time a prompt is shown. By default the
// service places the prompt.
func WithParent(p Parent) Option { return func(o *config) { o.parent = p } }

// Client is a session with the Secret Service.
type Client struct {
	conn    *dbus.Conn
	ownConn bool
	session dbus.ObjectPath
	key     []byte // nil in a plain session
	parent  Parent

	mu     sync.Mutex
	closed bool
}

// Open dials the session bus (unless [WithConn] gives a connection) and opens
// an encrypted session with the Secret Service (a plain one where the service
// has no key exchange). It returns an error matching
// [ErrUnavailable] when there is no bus or no service, and [ErrUnsupported]
// outside Linux.
func Open(ctx context.Context, opts ...Option) (*Client, error) {
	if runtime.GOOS != "linux" {
		return nil, ErrUnsupported
	}
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	c := &Client{conn: cfg.conn, parent: cfg.parent}
	if c.conn == nil {
		conn, err := dbus.DialSession(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		c.conn, c.ownConn = conn, true
	}
	if err := c.openSession(ctx); err != nil {
		c.release()
		return nil, c.wrap(err)
	}
	return c, nil
}

func (c *Client) release() {
	if c.ownConn {
		c.conn.Close()
	}
}

// Close ends the session with the service and closes the connection when the
// client dialed it.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := c.conn.Object(svcName, c.session).Call(ctx, sessIface+".Close")
	c.release()
	if err != nil && !isNoService(err) {
		return err
	}
	return nil
}

func (c *Client) svc() *dbus.Object { return c.conn.Object(svcName, svcPath) }

func (c *Client) check() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	return nil
}

func isNoService(err error) bool {
	var de *dbus.Error
	return errors.As(err, &de) && (de.Name == dbus.ErrorNameServiceUnknown || de.Name == dbus.ErrorNameNameHasNoOwner)
}

// wrap turns "the service is not there" into ErrUnavailable and leaves other
// errors as they are.
func (c *Client) wrap(err error) error {
	if isNoService(err) {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return err
}

// Search lists the items whose attributes include every one of attrs, in the
// order the service returns them, locked items included. An empty attrs lists
// nothing useful to most services; give at least one attribute.
func (c *Client) Search(ctx context.Context, attrs map[string]string) ([]Item, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	reply, err := c.svc().Call(ctx, svcIface+".SearchItems", attrsOrEmpty(attrs))
	if err != nil {
		return nil, c.wrap(err)
	}
	var unlocked, locked []dbus.ObjectPath
	if err := reply.Store(&unlocked, &locked); err != nil {
		return nil, fmt.Errorf("secret: SearchItems reply: %w", err)
	}
	if len(unlocked)+len(locked) > maxItems {
		return nil, fmt.Errorf("secret: the service returned %d items, more than the %d this client reads", len(unlocked)+len(locked), maxItems)
	}
	var items []Item
	for _, group := range []struct {
		paths  []dbus.ObjectPath
		locked bool
	}{{unlocked, false}, {locked, true}} {
		for _, p := range group.paths {
			it, err := c.describe(ctx, p)
			if err != nil {
				return nil, err
			}
			it.Locked = group.locked
			items = append(items, it)
		}
	}
	return items, nil
}

// identifies reports whether attrs narrow a search to something meant.
func identifies(attrs map[string]string) bool {
	for _, v := range attrs {
		if v != "" {
			return true
		}
	}
	return false
}

func attrsOrEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func (c *Client) prop(ctx context.Context, path dbus.ObjectPath, iface, name string) (dbus.Variant, error) {
	reply, err := c.conn.Object(svcName, path).Call(ctx, propsIface+".Get", iface, name)
	if err != nil {
		return dbus.Variant{}, c.wrap(err)
	}
	var v dbus.Variant
	if err := reply.Store(&v); err != nil {
		return dbus.Variant{}, fmt.Errorf("secret: property %s: %w", name, err)
	}
	return v, nil
}

func (c *Client) describe(ctx context.Context, p dbus.ObjectPath) (Item, error) {
	it := Item{Path: p}
	l, err := c.prop(ctx, p, itemIface, "Label")
	if err != nil {
		return it, err
	}
	it.Label, _ = l.Value.(string)
	a, err := c.prop(ctx, p, itemIface, "Attributes")
	if err != nil {
		return it, err
	}
	it.Attributes = stringMap(a.Value)
	return it, nil
}

// stringMap reads an a{ss} value in either of the decoder's forms.
func stringMap(v any) map[string]string {
	out := map[string]string{}
	switch m := v.(type) {
	case map[string]string:
		for k, s := range m {
			out[k] = s
		}
	case []dbus.DictEntry:
		for _, e := range m {
			k, _ := e.Key.(string)
			s, _ := e.Value.(string)
			out[k] = s
		}
	}
	return out
}

// Secret returns the value of item, unlocking it first (and so possibly
// showing the service's prompt) when it is locked.
func (c *Client) Secret(ctx context.Context, item Item) (Secret, error) {
	if err := c.check(); err != nil {
		return Secret{}, err
	}
	for attempt := 0; ; attempt++ {
		reply, err := c.conn.Object(svcName, item.Path).Call(ctx, itemIface+".GetSecret", c.session)
		if err == nil {
			var ws wireSecret
			if err := reply.Store(&ws); err != nil {
				return Secret{}, fmt.Errorf("secret: GetSecret reply: %w", err)
			}
			value, err := c.unseal(ws.Parameters, ws.Value)
			if err != nil {
				return Secret{}, fmt.Errorf("secret: GetSecret reply: %w", err)
			}
			return Secret{Value: value, ContentType: ws.ContentType}, nil
		}
		var de *dbus.Error
		if errors.As(err, &de) && de.Name == "org.freedesktop.Secret.Error.IsLocked" {
			if attempt > 0 {
				return Secret{}, ErrLocked
			}
			if uerr := c.Unlock(ctx, item); uerr != nil {
				return Secret{}, uerr
			}
			continue
		}
		return Secret{}, c.wrap(err)
	}
}

// Lookup returns the secret of the first item whose attributes include attrs,
// or [ErrNotFound]. A locked keyring is unlocked first (see [Client.Unlock]).
// Without a non-empty attribute value it fails with [ErrAttributes].
func (c *Client) Lookup(ctx context.Context, attrs map[string]string) (Secret, error) {
	if !identifies(attrs) {
		return Secret{}, ErrAttributes
	}
	items, err := c.Search(ctx, attrs)
	if err != nil {
		return Secret{}, err
	}
	if len(items) == 0 {
		return Secret{}, ErrNotFound
	}
	return c.Secret(ctx, items[0])
}

// Unlock asks the service to unlock the items (their collections). When the
// service needs the user it shows its own prompt and Unlock waits for the
// answer: it returns [ErrDismissed] when the user refuses, and the context's
// error when ctx ends first (the prompt is then dismissed).
func (c *Client) Unlock(ctx context.Context, items ...Item) error {
	if err := c.check(); err != nil {
		return err
	}
	paths := make([]dbus.ObjectPath, len(items))
	for i, it := range items {
		paths[i] = it.Path
	}
	return c.unlockPaths(ctx, paths)
}

func (c *Client) unlockPaths(ctx context.Context, paths []dbus.ObjectPath) error {
	reply, err := c.svc().Call(ctx, svcIface+".Unlock", paths)
	if err != nil {
		return c.wrap(err)
	}
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := reply.Store(&unlocked, &prompt); err != nil {
		return fmt.Errorf("secret: Unlock reply: %w", err)
	}
	if prompt == noPrompt {
		return nil
	}
	return c.runPrompt(ctx, prompt)
}

// runPrompt shows a prompt the service made and waits for its Completed signal
// (Secret Service API, Prompt object).
func (c *Client) runPrompt(ctx context.Context, prompt dbus.ObjectPath) error {
	done := make(chan bool, 1) // dismissed?
	sub, err := c.conn.Subscribe(ctx, dbus.MatchRule{Interface: promptIfc, Member: "Completed", Path: prompt}, func(m *dbus.Message) {
		var dismissed bool
		var result dbus.Variant
		if m.Store(&dismissed, &result) != nil {
			dismissed = true
		}
		select {
		case done <- dismissed:
		default:
		}
	})
	if err != nil {
		return c.wrap(err)
	}
	defer sub.Close(context.Background())
	obj := c.conn.Object(svcName, prompt)
	window := ""
	if c.parent != nil {
		window = c.parent.PortalParent()
	}
	if _, err := obj.Call(ctx, promptIfc+".Prompt", window); err != nil {
		return c.wrap(err)
	}
	select {
	case dismissed := <-done:
		if dismissed {
			return ErrDismissed
		}
		return nil
	case <-ctx.Done():
		dctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		obj.Call(dctx, promptIfc+".Dismiss")
		return ctx.Err()
	}
}

// StoreOption configures [Client.Store].
type StoreOption func(*storeConfig)

type storeConfig struct {
	replace     bool
	contentType string
}

// WithReplace chooses whether Store replaces an existing item that has the same
// attributes. The default is true.
func WithReplace(replace bool) StoreOption { return func(s *storeConfig) { s.replace = replace } }

// WithContentType sets the MIME type kept with the secret; the default is "text/plain".
func WithContentType(t string) StoreOption { return func(s *storeConfig) { s.contentType = t } }

// Store saves value in the default collection under label, findable by attrs. It
// unlocks the collection first when needed, and replaces an item with the same
// attributes unless [WithReplace](false) is given. It returns the stored item.
// Replacing (the default) needs a non-empty attribute value, else it fails
// with [ErrAttributes].
func (c *Client) Store(ctx context.Context, label string, attrs map[string]string, value []byte, opts ...StoreOption) (Item, error) {
	if err := c.check(); err != nil {
		return Item{}, err
	}
	cfg := storeConfig{replace: true, contentType: "text/plain"}
	for _, o := range opts {
		o(&cfg)
	}
	// Replacing "the item with these attributes" must not pick one at will.
	if cfg.replace && !identifies(attrs) {
		return Item{}, ErrAttributes
	}
	coll, err := c.defaultCollection(ctx)
	if err != nil {
		return Item{}, err
	}
	if err := c.unlockPaths(ctx, []dbus.ObjectPath{coll}); err != nil {
		return Item{}, err
	}
	attrVar, err := dbus.MakeVariant(attrsOrEmpty(attrs))
	if err != nil {
		return Item{}, err
	}
	props := map[string]dbus.Variant{
		itemLabelProp: {Sig: "s", Value: label},
		itemAttrsProp: attrVar,
	}
	parameters, data, err := c.seal(value)
	if err != nil {
		return Item{}, err
	}
	sec := wireSecret{Session: c.session, Parameters: parameters, Value: data, ContentType: cfg.contentType}
	reply, err := c.conn.Object(svcName, coll).Call(ctx, collIface+".CreateItem", props, sec, cfg.replace)
	if err != nil {
		return Item{}, c.wrap(err)
	}
	var item, prompt dbus.ObjectPath
	if err := reply.Store(&item, &prompt); err != nil {
		return Item{}, fmt.Errorf("secret: CreateItem reply: %w", err)
	}
	if prompt != noPrompt {
		if err := c.runPrompt(ctx, prompt); err != nil {
			return Item{}, err
		}
		// The item path arrives with the prompt's result; look it up by attributes.
		found, err := c.Search(ctx, attrs)
		if err != nil || len(found) == 0 {
			return Item{}, err
		}
		return found[0], nil
	}
	return c.describe(ctx, item)
}

func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// defaultCollection returns the collection behind the "default" alias,
// creating it (which may show a prompt) when the service has none.
func (c *Client) defaultCollection(ctx context.Context) (dbus.ObjectPath, error) {
	reply, err := c.svc().Call(ctx, svcIface+".ReadAlias", "default")
	if err != nil {
		return "", c.wrap(err)
	}
	var coll dbus.ObjectPath
	if err := reply.Store(&coll); err != nil {
		return "", fmt.Errorf("secret: ReadAlias reply: %w", err)
	}
	if coll != noPrompt && coll != "" {
		return coll, nil
	}
	props := map[string]dbus.Variant{collLabelProp: {Sig: "s", Value: "Default"}}
	reply, err = c.svc().Call(ctx, svcIface+".CreateCollection", props, "default")
	if err != nil {
		return "", c.wrap(err)
	}
	var prompt dbus.ObjectPath
	if err := reply.Store(&coll, &prompt); err != nil {
		return "", fmt.Errorf("secret: CreateCollection reply: %w", err)
	}
	if prompt != noPrompt {
		if err := c.runPrompt(ctx, prompt); err != nil {
			return "", err
		}
		reply, err = c.svc().Call(ctx, svcIface+".ReadAlias", "default")
		if err != nil {
			return "", c.wrap(err)
		}
		if err := reply.Store(&coll); err != nil {
			return "", err
		}
	}
	if coll == noPrompt || coll == "" {
		return "", ErrNoCollection
	}
	return coll, nil
}

// Delete removes every item whose attributes include attrs and reports how many it removed. It
// unlocks the keyring first when needed; an item that cannot be deleted stops the call with its
// error.
// Without a non-empty attribute value it deletes nothing and fails with
// [ErrAttributes].
func (c *Client) Delete(ctx context.Context, attrs map[string]string) (int, error) {
	// A search without attributes finds every item of every program.
	if !identifies(attrs) {
		return 0, ErrAttributes
	}
	items, err := c.Search(ctx, attrs)
	if err != nil {
		return 0, err
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	n := 0
	for _, it := range items {
		if it.Locked {
			if err := c.Unlock(ctx, it); err != nil {
				return n, err
			}
		}
		reply, err := c.conn.Object(svcName, it.Path).Call(ctx, itemIface+".Delete")
		if err != nil {
			return n, c.wrap(err)
		}
		var prompt dbus.ObjectPath
		if err := reply.Store(&prompt); err == nil && prompt != noPrompt {
			if err := c.runPrompt(ctx, prompt); err != nil {
				return n, err
			}
		}
		n++
	}
	return n, nil
}
