package gamepad

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
)

// Limits on a Database, which is fed from files and downloads.
const (
	// MaxDatabaseEntries is the most distinct devices a Database holds.
	MaxDatabaseEntries = 1 << 17
	// MaxDatabaseBytes is the most text AddFrom reads.
	MaxDatabaseBytes = 32 << 20
	// maxReported is how many line errors AddText keeps in its joined error.
	maxReported = 32
)

// ErrDatabaseFull is returned when a Database holds MaxDatabaseEntries devices.
var ErrDatabaseFull = errors.New("gamepad: mapping database full")

// ErrDatabaseTooLarge is returned by AddFrom when the input exceeds MaxDatabaseBytes.
var ErrDatabaseTooLarge = errors.New("gamepad: mapping database text too large")

// Platform returns the platform name mapping strings use for the running
// operating system: "Linux", "Windows", "Mac OS X", "Android" or "iOS"; ""
// elsewhere (including the browser, whose pads arrive already standard).
func Platform() string {
	switch runtime.GOOS {
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	case "darwin":
		return "Mac OS X"
	case "android":
		return "Android"
	case "ios":
		return "iOS"
	}
	return ""
}

// Database holds mappings for one platform and finds the one for a device.
// A mapping for another platform is skipped on add; one with no platform
// field applies everywhere. A Database is not safe for concurrent writes;
// concurrent Find calls are fine once adding has stopped.
type Database struct {
	platform string
	exact    map[string]*Mapping
	near     map[string]*Mapping
}

// NewDatabase returns an empty database for the platform (see Platform).
func NewDatabase(platform string) *Database {
	return &Database{platform: platform, exact: map[string]*Mapping{}, near: map[string]*Mapping{}}
}

// Len returns the number of devices the database holds.
func (d *Database) Len() int { return len(d.exact) }

// nearKey is a GUID without the two fields that vary between units of one
// model: the name checksum (digits 4 to 7) and the version (digits 24 to 27).
func nearKey(guid string) string { return guid[:4] + guid[8:24] + guid[28:] }

// Add parses one mapping string and stores it, replacing an earlier entry for
// the same device. It reports false with a nil error when the line is for
// another platform. A malformed line is an error wrapping ErrInvalidMapping.
func (d *Database) Add(line string) (bool, error) {
	m, err := ParseMapping(line)
	if err != nil {
		return false, err
	}
	return d.AddMapping(m)
}

// AddMapping stores a parsed mapping under the same rules as Add.
func (d *Database) AddMapping(m *Mapping) (bool, error) {
	if m.platform != "" && !strings.EqualFold(m.platform, d.platform) {
		return false, nil
	}
	if _, replaces := d.exact[m.guid]; !replaces && len(d.exact) >= MaxDatabaseEntries {
		return false, ErrDatabaseFull
	}
	d.exact[m.guid] = m
	d.near[nearKey(m.guid)] = m
	return true, nil
}

// AddText adds every mapping line of a database file and returns how many
// were stored. Blank lines, "#" comments and lines for other platforms are
// skipped without complaint; a malformed line is skipped and reported in the
// returned error (the first few, joined), so one bad line never loses the rest.
func (d *Database) AddText(text string) (int, error) {
	var errs []error
	added, bad := 0, 0
	for n := 1; text != ""; n++ {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		ok, err := d.Add(line)
		switch {
		case errors.Is(err, ErrDatabaseFull):
			return added, errors.Join(append(errs, err)...)
		case err != nil:
			if bad++; bad <= maxReported {
				errs = append(errs, fmt.Errorf("line %d: %w", n, err))
			}
		case ok:
			added++
		}
	}
	return added, errors.Join(errs...)
}

// AddFrom reads a database file from r (at most MaxDatabaseBytes) and adds it
// as AddText does.
func (d *Database) AddFrom(r io.Reader) (int, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxDatabaseBytes+1))
	if err != nil {
		return 0, err
	}
	if len(b) > MaxDatabaseBytes {
		return 0, ErrDatabaseTooLarge
	}
	return d.AddText(string(b))
}

// Find returns the mapping for a device GUID (32 hexadecimal digits, either
// case): the entry with that exact GUID, else the latest one that differs only
// in the name checksum or the version, which vary between units of one model.
func (d *Database) Find(guid string) (*Mapping, bool) {
	guid = strings.ToLower(guid)
	if !validGUID(guid) {
		return nil, false
	}
	if m, ok := d.exact[guid]; ok {
		return m, true
	}
	m, ok := d.near[nearKey(guid)]
	return m, ok
}
