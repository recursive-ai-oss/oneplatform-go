package shell

// A scheme has one key per user on Windows, which another program may have
// filled already. Registering therefore keeps what was in each value it
// writes, and unregistering puts it back: nothing is removed as a whole, so
// values and keys this package never wrote stay. The logic reaches the
// registry through claimStore.

import (
	"strconv"
	"unicode/utf16"
)

// ownerValue names the application that wrote a key.
const ownerValue = "OneAppId"

// claimValue is a registry value: its type and bytes.
type claimValue struct {
	kind uint32
	data string
}

// claimString is a REG_SZ value.
func claimString(s string) claimValue {
	b := make([]byte, 0, 2*len(s)+2)
	for _, u := range utf16.Encode([]rune(s + "\x00")) {
		b = append(b, byte(u), byte(u>>8))
	}
	return claimValue{1, string(b)}
}

type claimStore interface {
	// value reads a value; ok is false when there is none.
	value(key, name string) (v claimValue, ok bool, err error)
	set(key, name string, v claimValue) error
	remove(key, name string) error
	// removeTree removes a key of this package's own with all under it.
	removeTree(key string) error
	// removeEmpty removes a key that has no values and no subkeys.
	removeEmpty(key string) error
}

// The values a registration writes, under the scheme's key. The mark comes
// last, so that it is also put back last.
var schemeValues = [...]struct{ sub, name string }{
	{"", ""},
	{"", "URL Protocol"},
	{`\DefaultIcon`, ""},
	{`\shell\open\command`, ""},
	{"", ownerValue},
}

const (
	schemeCommand = 3
	schemeOwner   = 4
	// The record of one application is the subkey previousKey+appID: the
	// values it replaced, named by their index, and the command it wrote.
	previousKey  = `\OneAppPrevious.`
	writtenValue = "Command"
)

// schemeState says whether the key carries the application's mark, the command
// it recorded writing, and whether that command is still the key's.
func schemeState(s claimStore, key, appID string) (marked, recorded, current bool, err error) {
	owner, ok, err := s.value(key, ownerValue)
	if err != nil {
		return false, false, false, err
	}
	marked = ok && owner == claimString(appID)
	wrote, recorded, err := s.value(key+previousKey+appID, writtenValue)
	if err != nil {
		return false, false, false, err
	}
	command, ok, err := s.value(key+schemeValues[schemeCommand].sub, "")
	return marked, recorded, recorded && ok && command == wrote, err
}

// claimScheme writes data, in the order of schemeValues without the mark.
func claimScheme(s claimStore, key, appID string, data [schemeOwner]string) error {
	marked, recorded, current, err := schemeState(s, key, appID)
	if err != nil {
		return err
	}
	record := key + previousKey + appID
	// What is there is kept unless it is this application's own: written by it
	// before, or by its installer, which leaves the mark and no record.
	if !marked || recorded && !current {
		if err := s.removeTree(record); err != nil {
			return err
		}
		for i, at := range schemeValues {
			v, ok, err := s.value(key+at.sub, at.name)
			if err != nil {
				return err
			}
			// The application's own mark is never something to put back.
			if ok && !(i == schemeOwner && v == claimString(appID)) {
				if err := s.set(record, strconv.Itoa(i), v); err != nil {
					return err
				}
			}
		}
	}
	if err := s.set(record, writtenValue, claimString(data[schemeCommand])); err != nil {
		return err
	}
	for i, at := range schemeValues {
		v := appID
		if i != schemeOwner {
			v = data[i]
		}
		if err := s.set(key+at.sub, at.name, claimString(v)); err != nil {
			return err
		}
	}
	return nil
}

// releaseScheme undoes claimScheme. A key without the application's mark is
// left alone. Where the command is no longer the one written, another program
// has the scheme now and only the mark goes.
func releaseScheme(s claimStore, key, appID string) error {
	marked, recorded, current, err := schemeState(s, key, appID)
	if err != nil || !marked {
		return err
	}
	record := key + previousKey + appID
	if recorded && !current {
		if err := s.remove(key, ownerValue); err != nil {
			return err
		}
	} else {
		for i, at := range schemeValues {
			v, ok, err := s.value(record, strconv.Itoa(i))
			if err == nil && ok {
				err = s.set(key+at.sub, at.name, v)
			} else if err == nil {
				err = s.remove(key+at.sub, at.name)
			}
			if err != nil {
				return err
			}
		}
	}
	if err := s.removeTree(record); err != nil {
		return err
	}
	for _, sub := range []string{`\shell\open\command`, `\shell\open`, `\shell`, `\DefaultIcon`, ""} {
		if err := s.removeEmpty(key + sub); err != nil {
			return err
		}
	}
	return nil
}
