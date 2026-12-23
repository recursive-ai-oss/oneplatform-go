//go:build linux

package wl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// Bounds on what another client may offer (data-control and selection
// offers are untrusted input).
const (
	maxOfferMIMEs   = 256
	maxMIMELen      = 256
	maxLiveOffers   = 32
	maxReadLimit    = 256 << 20
	defaultReadSize = 64 << 20
)

// ErrTooLarge is returned by Selection.Read when the data exceeds the limit.
var ErrTooLarge = errors.New("wl: selection data exceeds the size limit")

// ErrNoSelection is returned by Selection.Read when nothing is offered or
// the type is not among the offered ones.
var ErrNoSelection = errors.New("wl: the selection does not offer that type")

type dataState struct {
	clip, prim Selection
}

// Selection is the clipboard or the primary selection of the seat.
type Selection struct {
	s       *Seat
	primary bool

	mimes   []string
	receive func(mime string, fd *os.File)
	// own holds the data this process serves while it owns the selection.
	own    map[string][]byte
	gen    int    // bumped by every Set, so a late cancel of an older source is ignored
	cancel func() // destroys our source
	set    func(mimes []string, send func(string, *os.File), cancelled func(), serial uint32) func()
	notify func()
}

// Clipboard returns the seat's clipboard (wl_data_device), or nil when the
// compositor has no seat or no data device manager.
func (s *Seat) Clipboard() *Selection {
	if s.dd.clip.s == nil {
		return nil
	}
	return &s.dd.clip
}

// Primary returns the primary selection (middle-click paste), or nil when
// the compositor offers no primary-selection protocol.
func (s *Seat) Primary() *Selection {
	if s.dd.prim.s == nil {
		return nil
	}
	return &s.dd.prim
}

// OnChange sets a function called on the loop goroutine whenever another
// client takes the selection or it is cleared.
func (sel *Selection) OnChange(fn func()) { sel.notify = fn }

// Offered lists the MIME types the current selection offers (empty when it
// is empty). The list is a copy.
func (sel *Selection) Offered() []string {
	if sel.own != nil {
		out := make([]string, 0, len(sel.own))
		for m := range sel.own {
			out = append(out, m)
		}
		slices.Sort(out)
		return out
	}
	return slices.Clone(sel.mimes)
}

// Owned reports whether this process owns the selection.
func (sel *Selection) Owned() bool { return sel.own != nil }

func (sel *Selection) changed() {
	if sel.notify != nil {
		sel.notify()
	}
}

// Set makes this process the selection owner and offers data under each
// MIME type. The map is copied. It uses the serial of the latest keyboard or
// pointer event, so it works while the user is interacting with the
// application.
func (sel *Selection) Set(data map[string][]byte) error {
	if len(data) == 0 {
		sel.Clear()
		return nil
	}
	if len(data) > maxOfferMIMEs {
		return fmt.Errorf("wl: %d MIME types offered, at most %d", len(data), maxOfferMIMEs)
	}
	own := make(map[string][]byte, len(data))
	mimes := make([]string, 0, len(data))
	for m, b := range data {
		if m == "" || len(m) > maxMIMELen {
			return fmt.Errorf("wl: bad MIME type %q", m)
		}
		own[m] = slices.Clone(b)
		mimes = append(mimes, m)
	}
	slices.Sort(mimes)
	if sel.cancel != nil {
		sel.cancel()
		sel.cancel = nil
	}
	sel.gen++
	gen := sel.gen
	sel.cancel = sel.set(mimes, func(mime string, fd *os.File) {
		b, ok := own[mime]
		if !ok {
			fd.Close()
			return
		}
		go func() { // the reader may be slow; never block the loop on the pipe
			defer fd.Close()
			_, _ = fd.Write(b)
		}()
	}, func() {
		// Another client took the selection.
		if sel.gen == gen {
			sel.own, sel.cancel = nil, nil
		}
	}, sel.s.serial)
	sel.own = own
	return nil
}

// Clear drops the selection this process owns.
func (sel *Selection) Clear() {
	if sel.cancel != nil {
		sel.cancel()
		sel.cancel = nil
	}
	sel.own = nil
	sel.set(nil, nil, nil, sel.s.serial)
}

// ReadAsync asks the owner for the data of one MIME type and calls done on
// the loop goroutine with it, or with an error. limit bounds the bytes
// accepted (default 64 MiB, at most 256 MiB).
func (sel *Selection) ReadAsync(mime string, limit int, done func([]byte, error)) {
	if b, ok := sel.own[mime]; ok && sel.own != nil {
		done(slices.Clone(b), nil)
		return
	}
	if limit <= 0 {
		limit = defaultReadSize
	}
	limit = min(limit, maxReadLimit)
	if sel.receive == nil || !slices.Contains(sel.mimes, mime) {
		done(nil, fmt.Errorf("%w: %q", ErrNoSelection, mime))
		return
	}
	r, w, err := os.Pipe()
	if err != nil {
		done(nil, err)
		return
	}
	sel.receive(mime, w)
	w.Close() // the compositor has its own copy of the descriptor
	d := sel.s.d
	go func() {
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		if err == nil && len(b) > limit {
			b, err = nil, ErrTooLarge
		}
		d.Post(func() { done(b, err) })
	}()
}

// Read is ReadAsync for another goroutine: it blocks until the data arrived,
// ctx ended or the limit was exceeded. Do not call it from the loop
// goroutine, which has to keep running to serve the request.
func (sel *Selection) Read(ctx context.Context, mime string, limit int) ([]byte, error) {
	type result struct {
		b   []byte
		err error
	}
	ch := make(chan result, 1)
	sel.s.d.Post(func() {
		sel.ReadAsync(mime, limit, func(b []byte, err error) { ch <- result{b, err} })
	})
	select {
	case r := <-ch:
		return r.b, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ---- wiring ----

// offerState collects the MIME types announced for one wl_data_offer before
// the selection event names it.
type offerState struct {
	mimes []string
	// The actions a drag source permits and the one negotiated.
	sourceActions, action wayland.DataDeviceManagerDndAction
}

func (o *offerState) add(m string) {
	if len(o.mimes) < maxOfferMIMEs && len(m) <= maxMIMELen {
		o.mimes = append(o.mimes, m)
	}
}

func (s *Seat) initData() {
	d := s.d
	// ext-data-control needs no focus and no input serial, so the clipboard
	// works for a program that was not the last thing the user touched; the
	// core wl_data_device is the fallback.
	// The core device is bound either way: drags arrive on it.
	control := s.initDataControl()
	if g, ok := wayland.Find(d.globals, "wl_data_device_manager"); ok {
		if m, err := wayland.Bind[wayland.DataDeviceManager](d.reg, g, 3); err == nil {
			dev := m.GetDataDevice(s.proxy)
			offers := map[*wayland.DataOffer]*offerState{}
			dev.OnDataOffer(func(o *wayland.DataOffer) {
				if len(offers) >= maxLiveOffers { // a flood of unused offers (drags)
					for old := range offers {
						old.Destroy()
						delete(offers, old)
						break
					}
				}
				st := &offerState{}
				offers[o] = st
				o.OnOffer(st.add)
				o.OnSourceActions(func(a wayland.DataDeviceManagerDndAction) { st.sourceActions = a })
				o.OnAction(func(a wayland.DataDeviceManagerDndAction) { st.action = a })
			})
			s.ddm, s.ddev = m, dev
			s.bindDrops(dev, offers)
			if control {
				// The clipboard is data control's; its offers here are unused.
				dev.OnSelection(func(o *wayland.DataOffer) {
					if o != nil {
						delete(offers, o)
						o.Destroy()
					}
				})
				s.initPrimary()
				return
			}
			sel := &s.dd.clip
			sel.s = s
			var cur *wayland.DataOffer
			dev.OnSelection(func(o *wayland.DataOffer) {
				if cur != nil {
					cur.Destroy()
					delete(offers, cur)
					cur = nil
				}
				if o == nil {
					sel.mimes, sel.receive = nil, nil
					sel.changed()
					return
				}
				cur = o
				if st := offers[o]; st != nil {
					sel.mimes = slices.Clone(st.mimes)
				}
				sel.receive = func(mime string, fd *os.File) { o.Receive(mime, fd) }
				sel.changed()
			})
			sel.set = func(mimes []string, send func(string, *os.File), cancelled func(), serial uint32) func() {
				if mimes == nil {
					dev.SetSelection(nil, serial)
					return nil
				}
				src := m.CreateDataSource()
				for _, mt := range mimes {
					src.Offer(mt)
				}
				src.OnSend(send)
				src.OnCancelled(func() { cancelled(); src.Destroy() })
				dev.SetSelection(src, serial)
				return src.Destroy
			}
		}
	}
	s.initPrimary()
}

func (s *Seat) initPrimary() {
	d := s.d
	if g, ok := wayland.Find(d.globals, "zwp_primary_selection_device_manager_v1"); ok {
		if m, err := wayland.Bind[wayland.ZwpPrimarySelectionDeviceManagerV1](d.reg, g, 1); err == nil {
			dev := m.GetDevice(s.proxy)
			sel := &s.dd.prim
			sel.s, sel.primary = s, true
			offers := map[*wayland.ZwpPrimarySelectionOfferV1]*offerState{}
			dev.OnDataOffer(func(o *wayland.ZwpPrimarySelectionOfferV1) {
				if len(offers) >= maxLiveOffers {
					for old := range offers {
						old.Destroy()
						delete(offers, old)
						break
					}
				}
				st := &offerState{}
				offers[o] = st
				o.OnOffer(st.add)
			})
			var cur *wayland.ZwpPrimarySelectionOfferV1
			dev.OnSelection(func(o *wayland.ZwpPrimarySelectionOfferV1) {
				if cur != nil {
					cur.Destroy()
					delete(offers, cur)
					cur = nil
				}
				if o == nil {
					sel.mimes, sel.receive = nil, nil
					sel.changed()
					return
				}
				cur = o
				if st := offers[o]; st != nil {
					sel.mimes = slices.Clone(st.mimes)
				}
				sel.receive = func(mime string, fd *os.File) { o.Receive(mime, fd) }
				sel.changed()
			})
			sel.set = func(mimes []string, send func(string, *os.File), cancelled func(), serial uint32) func() {
				if mimes == nil {
					dev.SetSelection(nil, serial)
					return nil
				}
				src := m.CreateSource()
				for _, mt := range mimes {
					src.Offer(mt)
				}
				src.OnSend(send)
				src.OnCancelled(func() { cancelled(); src.Destroy() })
				dev.SetSelection(src, serial)
				return src.Destroy
			}
		}
	}
}

// ReadNow is a blocking read for the loop goroutine: it asks the owner for
// one MIME type and waits for the data without dispatching events, so the
// owner must be another process (an owner in this process is answered from
// memory). ctx bounds the wait and limit the bytes accepted.
func (sel *Selection) ReadNow(ctx context.Context, mime string, limit int) ([]byte, error) {
	if sel.own != nil {
		if b, ok := sel.own[mime]; ok {
			return slices.Clone(b), nil
		}
		return nil, fmt.Errorf("%w: %q", ErrNoSelection, mime)
	}
	if limit <= 0 {
		limit = defaultReadSize
	}
	limit = min(limit, maxReadLimit)
	if sel.receive == nil || !slices.Contains(sel.mimes, mime) {
		return nil, fmt.Errorf("%w: %q", ErrNoSelection, mime)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	sel.receive(mime, w)
	w.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = r.SetReadDeadline(dl)
	}
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

// initDataControl wires the clipboard through ext_data_control_v1. It reports
// whether the protocol is there.
func (s *Seat) initDataControl() bool {
	d := s.d
	g, ok := wayland.Find(d.globals, "ext_data_control_manager_v1")
	if !ok {
		return false
	}
	m, err := wayland.Bind[wayland.ExtDataControlManagerV1](d.reg, g, 1)
	if err != nil {
		return false
	}
	dev := m.GetDataDevice(s.proxy)
	sel := &s.dd.clip
	sel.s = s
	offers := map[*wayland.ExtDataControlOfferV1]*offerState{}
	dev.OnDataOffer(func(o *wayland.ExtDataControlOfferV1) {
		if len(offers) >= maxLiveOffers {
			for old := range offers {
				old.Destroy()
				delete(offers, old)
				break
			}
		}
		st := &offerState{}
		offers[o] = st
		o.OnOffer(st.add)
	})
	var cur *wayland.ExtDataControlOfferV1
	dev.OnSelection(func(o *wayland.ExtDataControlOfferV1) {
		if cur != nil {
			cur.Destroy()
			delete(offers, cur)
			cur = nil
		}
		if o == nil {
			sel.mimes, sel.receive = nil, nil
			sel.changed()
			return
		}
		cur = o
		if st := offers[o]; st != nil {
			sel.mimes = slices.Clone(st.mimes)
		}
		sel.receive = func(mime string, fd *os.File) { o.Receive(mime, fd) }
		sel.changed()
	})
	// Primary-selection offers on this device are announced too; they are
	// destroyed unread (the primary selection has its own device).
	dev.OnPrimarySelection(func(o *wayland.ExtDataControlOfferV1) {
		if o != nil {
			delete(offers, o)
			o.Destroy()
		}
	})
	dev.OnFinished(func() { sel.mimes, sel.receive = nil, nil })
	sel.set = func(mimes []string, send func(string, *os.File), cancelled func(), _ uint32) func() {
		if mimes == nil {
			dev.SetSelection(nil)
			return nil
		}
		src := m.CreateDataSource()
		for _, mt := range mimes {
			src.Offer(mt)
		}
		src.OnSend(send)
		src.OnCancelled(func() { cancelled(); src.Destroy() })
		dev.SetSelection(src)
		return src.Destroy
	}
	return true
}
