//go:build linux

package wayland

import (
	"context"
	"fmt"
)

// Global is one entry of the compositor's registry.
type Global struct {
	// Name is the numeric name used to bind the global.
	Name uint32
	// Interface is the interface name, for example "wl_compositor".
	Interface string
	// Version is the newest version of the interface the compositor offers.
	Version uint32
}

// Registry fetches wl_registry, does a roundtrip and returns it with the
// globals the compositor advertised. The returned registry has no handlers:
// set OnGlobal and OnGlobalRemove on it to follow later changes.
func (c *Conn) Registry(ctx context.Context) (*Registry, []Global, error) {
	reg := c.display.GetRegistry()
	var globals []Global
	reg.OnGlobal(func(name uint32, iface string, version uint32) {
		globals = append(globals, Global{name, iface, version})
	})
	if err := c.Roundtrip(ctx); err != nil {
		return nil, nil, err
	}
	reg.OnGlobal(nil)
	return reg, globals, nil
}

// Find returns the first global with the given interface name.
func Find(globals []Global, iface string) (Global, bool) {
	for _, g := range globals {
		if g.Interface == iface {
			return g, true
		}
	}
	return Global{}, false
}

// Bind binds global g to a new proxy of type T:
//
//	comp, err := wayland.Bind[wayland.Compositor](reg, g, 6)
//
// The bound version is the lowest of version, the compositor's version of
// the global and the newest version this library knows. A version of 0 means
// the highest available. Bind fails if g is not an interface T.
func Bind[T any, PT interface {
	*T
	Proxy
}](reg *Registry, g Global, version uint32) (PT, error) {
	p := PT(new(T))
	if g.Interface != p.Interface() {
		return nil, fmt.Errorf("wayland: global %d is %s, not %s", g.Name, g.Interface, p.Interface())
	}
	v := g.Version
	if version != 0 && version < v {
		v = version
	}
	if m := p.MaxVersion(); m < v {
		v = m
	}
	p = newProxy[T, PT](reg.conn, v)
	reg.bind(g.Name, p)
	if err := reg.conn.Err(); err != nil {
		return nil, err
	}
	return p, nil
}
