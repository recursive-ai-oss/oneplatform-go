//go:build darwin && !ios && (amd64 || arm64)

package spelling

import (
	"errors"
	"math"
	"strings"
	"unicode/utf16"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const noDictionaryHint = " (add it in System Settings, Keyboard)"

// NSNotFound is NSIntegerMax.
const notFound = uintptr(math.MaxInt)

// system is NSSpellChecker.
type system struct{}

func systemProviders() []provider { return []provider{system{}, installed()} }

func sharedChecker() ns.ID { return ns.Send(ns.Class("NSSpellChecker"), "sharedSpellChecker") }

func stringArray(a ns.ID) []string {
	var out []string
	n := ns.Send(a, "count")
	for i := range min(n, 1024) {
		if s, err := ns.GoString(ns.ID(ns.Send(a, "objectAtIndex:", i)), 4096); err == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// identifiers maps each tag to the identifier NSSpellChecker has for it.
func identifiers() map[string]string {
	out := map[string]string{}
	ns.Pool(func() {
		for _, id := range stringArray(ns.ID(ns.Send(sharedChecker(), "availableLanguages"))) {
			out[strings.ReplaceAll(id, "_", "-")] = id
		}
	})
	return out
}

func (system) languages() (out []string, _ error) {
	for tag := range identifiers() {
		out = append(out, tag)
	}
	return out, nil
}

func userLanguage() (tag string) {
	ns.Pool(func() {
		if l := stringArray(ns.ID(ns.Send(ns.Class("NSLocale"), "preferredLanguages"))); len(l) > 0 {
			tag = l[0]
		}
	})
	return tag
}

func (system) open(tag string) (engine, error) {
	e := &systemChecker{language: identifiers()[tag]}
	ns.Pool(func() {
		e.document = ns.Send(ns.Class("NSSpellChecker"), "uniqueSpellDocumentTag")
	})
	if sharedChecker() == 0 {
		return nil, errors.New("no NSSpellChecker")
	}
	return e, nil
}

type systemChecker struct {
	language string
	document uintptr
}

// check asks for one misspelling after another. NSString counts in UTF-16.
func (e *systemChecker) check(text string) (out []Range, err error) {
	ns.Pool(func() {
		s, language := ns.String(text), ns.String(e.language)
		units := offsets(text)
		for from := 0; from < len(units)-1; {
			r := ns.GetRange(sharedChecker(), "checkSpellingOfString:startingAt:language:wrap:inSpellDocumentWithTag:wordCount:",
				uintptr(s), uintptr(from), uintptr(language), 0, e.document, 0)
			if r.Location == notFound || r.Length == 0 || int(r.Location) < from || int(r.Location+r.Length) >= len(units) {
				return
			}
			from = int(r.Location + r.Length)
			if a, b := units[r.Location], units[from]; a >= 0 && b >= 0 {
				out = append(out, Range{a, b})
			}
		}
	})
	return out, nil
}

// offsets maps each UTF-16 offset of text, its length included, to the byte
// offset; -1 is the middle of a surrogate pair.
func offsets(text string) []int {
	out := make([]int, 0, len(text)+1)
	for i, r := range text {
		out = append(out, i)
		if utf16.RuneLen(r) == 2 {
			out = append(out, -1)
		}
	}
	return append(out, len(text))
}

func (e *systemChecker) suggest(word string, max int) (out []string, err error) {
	ns.Pool(func() {
		n := 0
		for _, r := range word {
			n += utf16.RuneLen(r)
		}
		// The range argument is passed as its two words.
		a := ns.Send(sharedChecker(), "guessesForWordRange:inString:language:inSpellDocumentWithTag:",
			0, uintptr(n), uintptr(ns.String(word)), uintptr(ns.String(e.language)), e.document)
		out = stringArray(ns.ID(a))
	})
	return out[:min(len(out), max)], nil
}

func (e *systemChecker) close() {
	ns.Pool(func() { ns.Send(sharedChecker(), "closeSpellDocumentWithTag:", e.document) })
}
