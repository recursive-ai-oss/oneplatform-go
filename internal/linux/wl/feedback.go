//go:build linux

package wl

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"sync"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// modInvalid is DRM_FORMAT_MOD_INVALID: the implicit modifier of a format
// announced without any (linux-dmabuf version 3 "format" event).
const modInvalid = 0x00ffffffffffffff

// Bounds on what a compositor's feedback may claim.
const (
	maxTranches    = 64
	maxTrancheEnts = 1 << 16
)

// Tranche is one preference tranche of dma-buf feedback
// (zwp_linux_dmabuf_feedback_v1): formats for one target device, listed from
// the most to the least preferred tranche.
type Tranche struct {
	// Device is the target device (dev_t bytes), nil when none was sent.
	Device []byte
	// Flags are the tranche flags; bit 0 means direct scan-out.
	Flags   uint32
	Formats []DmabufFormat
}

// Feedback is one complete, atomic feedback round.
type Feedback struct {
	// MainDevice is the device the compositor prefers buffers to be
	// importable by (dev_t bytes), nil when unknown.
	MainDevice []byte
	Tranches   []Tranche
}

func (f Feedback) clone() Feedback {
	o := Feedback{MainDevice: append([]byte(nil), f.MainDevice...)}
	for _, t := range f.Tranches {
		o.Tranches = append(o.Tranches, Tranche{Device: append([]byte(nil), t.Device...), Flags: t.Flags, Formats: append([]DmabufFormat(nil), t.Formats...)})
	}
	return o
}

// MainDeviceFormats lists the formats of the tranches that target the main
// device, most preferred first and without duplicates; buffers rendered on
// that device import with them. When no tranche names the main device (or it
// is unknown) every tranche counts.
func (f Feedback) MainDeviceFormats() []DmabufFormat {
	var out []DmabufFormat
	seen := map[DmabufFormat]bool{}
	pass := func(onlyMain bool) {
		for _, t := range f.Tranches {
			if onlyMain && !bytes.Equal(t.Device, f.MainDevice) {
				continue
			}
			for _, e := range t.Formats {
				if !seen[e] && len(out) < maxDmabufFormats {
					seen[e] = true
					out = append(out, e)
				}
			}
		}
	}
	if len(f.MainDevice) > 0 {
		pass(true)
	}
	if len(out) == 0 {
		pass(false)
	}
	return out
}

// feedbackDecoder accumulates the events of one feedback object. Events of a
// round are staged and become visible only at done, because the protocol
// treats a round as atomic.
type feedbackDecoder struct {
	table []DmabufFormat
	main  []byte
	cur   Tranche
	done  []Tranche
}

func (d *feedbackDecoder) setTable(fd io.Reader, size uint32) {
	d.table = readFormatTable(fd, size)
}

func (d *feedbackDecoder) mainDevice(dev []byte) {
	// A new round starts with main_device.
	d.main = append([]byte(nil), dev...)
	d.done = nil
	d.cur = Tranche{}
}

func (d *feedbackDecoder) targetDevice(dev []byte) { d.cur.Device = append([]byte(nil), dev...) }

func (d *feedbackDecoder) flags(f uint32) { d.cur.Flags = f }

// formats resolves table indices (u16, native byte order of the compositor,
// little endian here as for the table); an index past the table is ignored.
func (d *feedbackDecoder) formats(idx []byte) {
	for i := 0; i+2 <= len(idx) && len(d.cur.Formats) < maxTrancheEnts; i += 2 {
		if n := int(binary.LittleEndian.Uint16(idx[i:])); n < len(d.table) {
			d.cur.Formats = append(d.cur.Formats, d.table[n])
		}
	}
}

func (d *feedbackDecoder) trancheDone() {
	if len(d.done) < maxTranches {
		d.done = append(d.done, d.cur)
	}
	d.cur = Tranche{}
}

// finish returns the completed round.
func (d *feedbackDecoder) finish() Feedback {
	f := Feedback{MainDevice: d.main, Tranches: d.done}
	d.done, d.cur = nil, Tranche{}
	return f
}

// readFormatTable decodes the compositor's format table: entries of format
// (u32), padding (u32) and modifier (u64), little endian
// (linux-dmabuf-v1, zwp_linux_dmabuf_feedback_v1.format_table). The claimed
// size is checked first, and a short table yields the whole entries it has.
func readFormatTable(r io.Reader, size uint32) []DmabufFormat {
	if size == 0 || size > maxFormatTable {
		return nil
	}
	buf := make([]byte, size)
	n, _ := io.ReadFull(r, buf)
	buf = buf[:n/16*16]
	out := make([]DmabufFormat, 0, len(buf)/16)
	for i := 0; i < len(buf); i += 16 {
		out = append(out, DmabufFormat{
			Fourcc:   binary.LittleEndian.Uint32(buf[i:]),
			Modifier: binary.LittleEndian.Uint64(buf[i+8:]),
		})
	}
	return out
}

// bindFeedback wires a feedback object to a decoder; apply gets each
// completed round with mu held.
func bindFeedback(fb *wayland.ZwpLinuxDmabufFeedbackV1, mu *sync.Mutex, dec *feedbackDecoder, apply func(Feedback)) {
	fb.OnFormatTable(func(fd *os.File, size uint32) {
		defer fd.Close()
		mu.Lock()
		dec.setTable(io.NewSectionReader(fd, 0, int64(size)), size)
		mu.Unlock()
	})
	fb.OnMainDevice(func(dev []byte) { mu.Lock(); dec.mainDevice(dev); mu.Unlock() })
	fb.OnTrancheTargetDevice(func(dev []byte) { mu.Lock(); dec.targetDevice(dev); mu.Unlock() })
	fb.OnTrancheFlags(func(f wayland.ZwpLinuxDmabufFeedbackV1TrancheFlags) { mu.Lock(); dec.flags(uint32(f)); mu.Unlock() })
	fb.OnTrancheFormats(func(idx []byte) { mu.Lock(); dec.formats(idx); mu.Unlock() })
	fb.OnTrancheDone(func() { mu.Lock(); dec.trancheDone(); mu.Unlock() })
	fb.OnDone(func() { mu.Lock(); apply(dec.finish()); mu.Unlock() })
}

// v3Formats collects linux-dmabuf version 3 format and modifier events.
type v3Formats struct {
	order []uint32
	mods  map[uint32][]uint64
}

func (v *v3Formats) entry(f uint32) bool {
	if v.mods == nil {
		v.mods = map[uint32][]uint64{}
	}
	if _, ok := v.mods[f]; !ok {
		if len(v.order) >= maxDmabufFormats {
			return false
		}
		v.order = append(v.order, f)
		v.mods[f] = nil
	}
	return true
}

func (v *v3Formats) addFormat(f uint32) { v.entry(f) }

func (v *v3Formats) addModifier(f uint32, m uint64) {
	if !v.entry(f) {
		return
	}
	for _, x := range v.mods[f] {
		if x == m {
			return
		}
	}
	if len(v.mods[f]) < maxDmabufFormats {
		v.mods[f] = append(v.mods[f], m)
	}
}

// list flattens the events; a format announced without modifier events has
// the implicit modifier.
func (v *v3Formats) list() []DmabufFormat {
	var out []DmabufFormat
	for _, f := range v.order {
		ms := v.mods[f]
		if len(ms) == 0 {
			ms = []uint64{modInvalid}
		}
		for _, m := range ms {
			out = append(out, DmabufFormat{Fourcc: f, Modifier: m})
		}
	}
	return out
}
