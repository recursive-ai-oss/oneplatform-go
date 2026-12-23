//go:build windows

package windows

import "errors"

// The Spell Checking API (spellcheck.h,
// https://learn.microsoft.com/windows/win32/api/spellcheck/). Method indexes
// count IUnknown's three.
var (
	clsidSpellCheckerFactory = GUID{0x7AB36653, 0x1796, 0x484B, [8]byte{0xBD, 0xFA, 0xE7, 0x4F, 0x1D, 0xB7, 0xC1, 0xDC}}
	iidSpellCheckerFactory   = GUID{0x8E018A9D, 0x2415, 0x4677, [8]byte{0xBF, 0x08, 0x79, 0x4E, 0xA6, 0x1F, 0x94, 0xBB}}
)

// Bounds on what the checker is asked and believed to answer, in UTF-16 units
// and entries.
const (
	maxSpellWord        = 256
	maxSpellSuggestions = 64
)

// ErrNoSpellLanguage reports that Windows has no spell checker for a language.
var ErrNoSpellLanguage = errors.New("windows: no spell checker for the language")

// SpellChecker is an ISpellChecker. It belongs to the thread, in a COM
// apartment, that made it.
type SpellChecker struct{ p uintptr }

// SpellFactory is an ISpellCheckerFactory. It belongs to the apartment that
// made it.
type SpellFactory struct{ p uintptr }

// NewSpellFactory makes the factory. The calling thread is in a COM apartment.
func NewSpellFactory() (SpellFactory, error) {
	p, h := CoCreateInstance(&clsidSpellCheckerFactory, &iidSpellCheckerFactory)
	if h.Failed() {
		return SpellFactory{}, h
	}
	return SpellFactory{p}, nil
}

// Valid reports whether there is a factory.
func (f SpellFactory) Valid() bool { return f.p != 0 }

// Release drops the factory.
func (f SpellFactory) Release() {
	if f.p != 0 {
		Release(f.p)
	}
}

// NewSpellChecker makes a checker for a language tag
// (ISpellCheckerFactory::IsSupported and CreateSpellChecker).
func (f SpellFactory) NewSpellChecker(language string) (SpellChecker, error) {
	tag := UTF16(language)
	var supported int32
	if h := vtblInvoke(f.p, 4, elems(tag), ref(&supported)); h.Failed() {
		return SpellChecker{}, h
	}
	if supported == 0 {
		return SpellChecker{}, ErrNoSpellLanguage
	}
	var c SpellChecker
	if h := vtblInvoke(f.p, 5, elems(tag), ref(&c.p)); h.Failed() {
		return SpellChecker{}, h
	}
	return c, nil
}

// Release drops the checker.
func (c SpellChecker) Release() {
	if c.p != 0 {
		Release(c.p)
	}
}

// Correct reports whether ISpellChecker::Check finds nothing wrong with word.
// A word longer than the bound is reported correct.
func (c SpellChecker) Correct(word string) (bool, error) {
	u := UTF16(word)
	if len(u) > maxSpellWord {
		return true, nil
	}
	var errs uintptr
	if h := vtblInvoke(c.p, 4, elems(u), ref(&errs)); h.Failed() {
		return false, h
	}
	defer Release(errs)
	// IEnumSpellingError::Next answers S_OK with an error, S_FALSE at the end.
	var first uintptr
	h := vtblInvoke(errs, 3, ref(&first))
	if h.Failed() {
		return false, h
	}
	if first != 0 {
		Release(first)
	}
	return h != 0, nil
}

// Suggest returns at most max of ISpellChecker::Suggest's answers, best first.
func (c SpellChecker) Suggest(word string, max int) ([]string, error) {
	u := UTF16(word)
	if len(u) > maxSpellWord || max <= 0 {
		return nil, nil
	}
	var list uintptr
	if h := vtblInvoke(c.p, 5, elems(u), ref(&list)); h.Failed() {
		return nil, h
	}
	defer Release(list)
	var out []string
	for len(out) < min(max, maxSpellSuggestions) {
		// IEnumString::Next: one string, which the caller frees.
		var p uintptr
		var n uint32
		h := vtblInvoke(list, 3, val(1), ref(&p), ref(&n))
		if h.Failed() {
			return out, h
		}
		if n == 0 || p == 0 {
			break
		}
		s, ok := ReadWString(p, maxSpellWord)
		pCoTaskMemFree.Call(p)
		if ok {
			out = append(out, s)
		}
	}
	return out, nil
}

var pGetUserDefaultLocale = lazy(kernel32, "GetUserDefaultLocaleName")

const maxSpellLanguages = 1024

// UserLocale is the user's locale tag, such as "en-GB", or "".
func UserLocale() string {
	var b [85]uint16 // LOCALE_NAME_MAX_LENGTH
	if n, _ := pGetUserDefaultLocale.invoke(elems(b[:]), val(uintptr(len(b)))); n == 0 {
		return ""
	}
	return FromUTF16(b[:])
}

// Languages lists the tags Windows has a checker for
// (ISpellCheckerFactory::get_SupportedLanguages).
func (f SpellFactory) Languages() ([]string, error) {
	var list uintptr
	if h := vtblInvoke(f.p, 3, ref(&list)); h.Failed() {
		return nil, h
	}
	defer Release(list)
	var out []string
	for len(out) < maxSpellLanguages {
		var p uintptr
		var n uint32
		h := vtblInvoke(list, 3, val(1), ref(&p), ref(&n))
		if h.Failed() {
			return out, h
		}
		if n == 0 || p == 0 {
			break
		}
		s, ok := ReadWString(p, 85)
		pCoTaskMemFree.Call(p)
		if ok {
			out = append(out, s)
		}
	}
	return out, nil
}
