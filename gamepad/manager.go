package gamepad

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"io"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// ErrUnsupportedPlatform is returned by [NewManager] on systems whose gamepad
// devices this package does not read (everything but Linux, Windows and
// macOS).
var ErrUnsupportedPlatform = errs.Unsupported("gamepad: reading devices is not supported on this system")

// ManagerOption changes how [NewManager] works.
type ManagerOption func(*managerConfig)

type managerConfig struct {
	db      *Database
	dz      DeadZones
	dir     string
	backlog int
}

// WithDeadZones sets the dead zones applied to every device's sticks and
// triggers; the default filters nothing.
func WithDeadZones(dz DeadZones) ManagerOption { return func(c *managerConfig) { c.dz = dz } }

// WithDatabase gives the manager an existing mapping database to look devices
// up in. The manager and the caller must not use it at the same time; prefer
// [Manager.AddMappings].
func WithDatabase(db *Database) ManagerOption { return func(c *managerConfig) { c.db = db } }

// WithDeviceDirectory reads devices from dir instead of /dev/input (Linux).
func WithDeviceDirectory(dir string) ManagerOption { return func(c *managerConfig) { c.dir = dir } }

// WithEventBacklog sets how many events [Manager.Events] buffers before it
// drops the newest; the default is 1024.
func WithEventBacklog(n int) ManagerOption { return func(c *managerConfig) { c.backlog = n } }

// rumbler plays force-feedback on one device.
type rumbler interface {
	rumble(strong, weak uint16, lengthMS uint16) error
}

// Manager finds the gamepads a system has, keeps their state on the standard
// layout and reports changes, including plug and unplug. On Linux it reads
// /dev/input/event* devices: a device is a gamepad when it has gamepad or
// joystick buttons and absolute axes; its mapping comes from the database by
// GUID, else the kernel's standard layout applies (Linux Gamepad
// Specification). Devices that cannot be opened yet (permissions are set a
// moment after a device appears) are retried when their permissions change and
// on [Manager.Rescan]. On Windows it reads XInput's four controllers.
//
// On macOS it reads the GameController framework, which asks for no
// permission and already has every pad on the standard layout, so the mapping
// database is not consulted and no pad rumbles. The framework finds pads and
// takes in their input while the main run loop turns (an App that pumps).
//
// All methods are safe for concurrent use. Events arrive on [Manager.Events];
// state is always current in [Manager.Pad], so a program that polls once a
// frame loses nothing if the channel overflows.
type Manager struct {
	cfg managerConfig

	mu      sync.Mutex
	db      *Database
	pads    Pads
	devs    map[PadID]*device
	closed  bool
	events  chan Event
	dropped atomic.Uint64

	back backend
}

// device is one open gamepad.
type device struct {
	id     PadID
	name   string
	closer io.Closer
	rum    rumbler // nil when the pad has no motors
}

// NewManager starts looking for gamepads. Pads already present appear as
// Connected events on [Manager.Events]. Close the manager when done: it holds
// device files open.
func NewManager(opts ...ManagerOption) (*Manager, error) {
	m := &Manager{cfg: managerConfig{dir: "/dev/input", backlog: 1024}, devs: map[PadID]*device{}}
	for _, o := range opts {
		o(&m.cfg)
	}
	if m.cfg.backlog < 1 {
		m.cfg.backlog = 1
	}
	m.db = m.cfg.db
	if m.db == nil {
		m.db = NewDatabase(Platform())
	}
	m.events = make(chan Event, m.cfg.backlog)
	if err := m.startBackend(); err != nil {
		return nil, err
	}
	return m, nil
}

// Events returns the channel changes arrive on. It is closed by
// [Manager.Close]. If the receiver falls more than the backlog behind, the
// newest events are dropped and counted by [Manager.Dropped].
func (m *Manager) Events() <-chan Event { return m.events }

// Dropped returns how many events were dropped because the channel was full.
func (m *Manager) Dropped() uint64 { return m.dropped.Load() }

// AddMappings adds mapping strings (SDL_GameControllerDB text) for the
// manager's platform and returns how many devices were added. A pad that is
// already connected keeps the layout it was found with; call [Manager.Rescan]
// after unplugging, or add mappings first.
func (m *Manager) AddMappings(text string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.db.AddText(text)
}

// MappingCount returns how many devices the mapping database holds.
func (m *Manager) MappingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.db.Len()
}

// FindMapping returns the mapping the database holds for a device GUID.
func (m *Manager) FindMapping(guid string) (*Mapping, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.db.Find(guid)
}

// Pad returns a copy of a connected pad.
func (m *Manager) Pad(id PadID) (Pad, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pads.Pad(id)
}

// Pads returns copies of the connected pads in connection order.
func (m *Manager) Pads() []Pad {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Pad
	for id := range m.sortedIDs() {
		if p, ok := m.pads.Pad(id); ok {
			out = append(out, p)
		}
	}
	return out
}

// Rumble runs the pad's motors: low is the heavy low-frequency motor, high the
// light one, each from 0 to 1, for the duration (at most 32 seconds). It
// reports false, without error, when the pad is gone or has no motors.
func (m *Manager) Rumble(id PadID, low, high float64, d time.Duration) bool {
	m.mu.Lock()
	dev := m.devs[id]
	m.mu.Unlock()
	if dev == nil || dev.rum == nil {
		return false
	}
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	if ms > 0x7fff {
		ms = 0x7fff
	}
	return dev.rum.rumble(magnitude(low), magnitude(high), uint16(ms)) == nil
}

func magnitude(v float64) uint16 {
	if v != v {
		return 0
	}
	return uint16(math.Round(math.Max(0, math.Min(1, v)) * 0xffff))
}

// Rescan forgets devices that failed to open and looks again. A device that
// works keeps working.
func (m *Manager) Rescan() { m.rescan() }

// Close stops watching, releases every device file and closes the event
// channel. It is safe to call twice.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	err := m.stopBackend()
	m.mu.Lock()
	defer m.mu.Unlock()
	close(m.events)
	return err
}

// emit sends events without blocking; the caller holds m.mu.
func (m *Manager) emit(ev []Event) {
	for _, e := range ev {
		select {
		case m.events <- e:
		default:
			m.dropped.Add(1)
		}
	}
}

// attach registers a found device as a pad and announces it; the caller holds
// no lock. It returns false when the manager is closed or full.
func (m *Manager) attach(dev *device, mapped bool) (PadID, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0, false
	}
	id, ev, err := m.pads.Connect(dev.name, mapped, dev.rum != nil)
	if err != nil {
		return 0, false
	}
	dev.id = id
	m.devs[id] = dev
	m.emit(ev)
	return id, true
}

// update applies a decoded state to a pad.
func (m *Manager) update(id PadID, next State) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	if ev, err := m.pads.Update(id, next); err == nil {
		m.emit(ev)
	}
}

// detach removes a pad whose device went away.
func (m *Manager) detach(id PadID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.devs, id)
	if m.closed {
		return
	}
	if ev, err := m.pads.Disconnect(id); err == nil {
		m.emit(ev)
	}
}

// sortedIDs yields the connected pads' IDs in connection order.
func (m *Manager) sortedIDs() func(yield func(PadID) bool) {
	return func(yield func(PadID) bool) {
		for _, p := range m.pads.pads {
			if !yield(p.ID) {
				return
			}
		}
	}
}

// lookup finds the mapping for a device GUID under the lock.
func (m *Manager) lookup(guid string) *Mapping {
	m.mu.Lock()
	defer m.mu.Unlock()
	mp, _ := m.db.Find(guid)
	return mp
}
