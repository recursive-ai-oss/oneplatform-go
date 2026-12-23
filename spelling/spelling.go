// Package spelling checks the spelling of text and suggests corrections.
//
// Windows and macOS use the system's spell checker, and installed Hunspell
// dictionaries for a language it lacks. Linux has no checker of its own, so the
// package reads the dictionaries installed there; a program may also bring
// dictionaries of its own, which are then the only ones read, on every system. A web
// page has the browser's own checker and none for programs.
//
// Words a program adds are kept by the package, not written to the lists the
// system shares with other programs.
//
// A [Checker] is safe for concurrent use, except on macOS, where it must be
// used from the main thread, as AppKit requires.
package spelling

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrUnavailable matches every [*UnavailableError] under errors.Is.
	ErrUnavailable = errs.Unsupported("spelling: no spell checker")
	// ErrInvalidWord means a word for [Checker.Add], [Checker.Remove] or
	// [Checker.Ignore] is empty, holds white space, has no letter or is longer
	// than 64 characters.
	ErrInvalidWord = errors.New("spelling: not a word")
	// ErrTooLong means a text is longer than [MaxText].
	ErrTooLong = errors.New("spelling: text too long")
	// ErrClosed means the checker is closed.
	ErrClosed = errors.New("spelling: checker closed")
)

// MaxText is the longest text one [Checker.Check] takes, in bytes.
const MaxText = 1 << 20

const (
	maxWordRunes   = 64
	maxSuggestions = 32
	maxListBytes   = 4 << 20
	maxListWords   = 100000
)

// UnavailableError means there is no checker for a language: the system has
// none, or no dictionary for it. It also matches errors.ErrUnsupported.
type UnavailableError struct {
	// Language is the tag asked for.
	Language string
	// Reason says what is missing.
	Reason string
}

// Error returns the reason.
func (e *UnavailableError) Error() string { return "spelling: " + e.Reason }

// Is reports whether target is [ErrUnavailable] or errors.ErrUnsupported.
func (e *UnavailableError) Is(target error) bool {
	return target == ErrUnavailable || target == errors.ErrUnsupported
}

// Range is a misspelled word: text[Start:End], in bytes.
type Range struct{ Start, End int }

type config struct {
	language string
	dirs     []string
	list     string
}

// Option configures [New] and [Languages].
type Option func(*config)

// WithLanguage asks for a language by its tag, such as "en-GB" or "de". The
// default is the user's language, then "en-US".
func WithLanguage(tag string) Option { return func(c *config) { c.language = tag } }

// WithDictionaryDirs reads Hunspell dictionaries (pairs of .aff and .dic
// files named like en_US) from these folders, on every system, instead of the
// system's checker or installed dictionaries.
func WithDictionaryDirs(dirs ...string) Option {
	return func(c *config) { c.dirs = slices.Clone(dirs) }
}

// WithWordList keeps the words given to [Checker.Add] in the file at path, one
// a line, and reads the words already there. Without it they last as long as
// the checker.
func WithWordList(path string) Option { return func(c *config) { c.list = path } }

// engine is one system's checker.
type engine interface {
	// check returns the misspelled ranges of a valid UTF-8 text.
	check(text string) ([]Range, error)
	suggest(word string, max int) ([]string, error)
	close()
}

// provider finds checkers: the system's, or the dictionaries of some folders.
type provider interface {
	languages() ([]string, error)
	open(tag string) (engine, error)
}

// providers lists where checkers come from, the preferred first.
func providers(c *config) []provider {
	if c.dirs != nil {
		return []provider{dictionaries(c.dirs)}
	}
	return systemProviders()
}

// UserLanguage is the tag of the user's language, such as "de-DE", or "" when
// the system names none: the locale variables on Linux, the user's settings on
// Windows and macOS.
func UserLanguage() string { return strings.ReplaceAll(userLanguage(), "_", "-") }

// Languages lists the tags there is a checker for, sorted.
func Languages(opts ...Option) []string {
	var c config
	for _, o := range opts {
		o(&c)
	}
	var l []string
	for _, p := range providers(&c) {
		var tags []string
		// A provider that cannot list its languages adds none.
		_ = retry(func() (err error) { tags, err = p.languages(); return err })
		l = append(l, tags...)
	}
	slices.Sort(l)
	return slices.Compact(l)
}

// Checker checks text in one language.
type Checker struct {
	mu       sync.Mutex
	engine   engine // nil once closed
	language string
	list     string
	words    map[string]bool // added
	ignored  map[string]bool
	capitals map[string]bool // the all-capital forms of both; nil when stale
	onChange []func()
}

// New returns a checker. The error is a [*UnavailableError] when there is none
// for the language, or says why the word list cannot be read.
func New(opts ...Option) (*Checker, error) {
	var c config
	for _, o := range opts {
		o(&c)
	}
	wanted := []string{c.language}
	if c.language == "" {
		wanted = []string{UserLanguage(), "en-US"}
	}
	words, err := readList(c.list)
	if err != nil {
		return nil, err
	}
	e, tag, err := open(providers(&c), wanted)
	if err != nil {
		return nil, err
	}
	return &Checker{engine: e, language: tag, list: c.list, words: words, ignored: map[string]bool{}}, nil
}

// transientError marks a failure of a system service that may well not happen
// again.
type transientError struct{ error }

func (e transientError) Unwrap() error { return e.error }

// retryAfter are the waits before a transient failure is tried again.
var retryAfter = [...]time.Duration{20 * time.Millisecond, 100 * time.Millisecond}

func retry(f func() error) error {
	err := f()
	for _, wait := range retryAfter {
		if !errors.As(err, new(transientError)) {
			break
		}
		time.Sleep(wait)
		err = f()
	}
	return err
}

// open returns the first checker that serves a wanted language. A dialect of
// another country serves only when the language asked for is not installed:
// once that one has failed to open, such as a damaged dictionary, only the
// same tag from another provider will do.
func open(from []provider, wanted []string) (engine, string, error) {
	var failed *UnavailableError
	norm := func(tag string) string { return strings.ToLower(strings.ReplaceAll(tag, "-", "_")) }
	for _, w := range wanted {
		if w == "" {
			continue
		}
		// only is set when nothing but the tag asked for may answer.
		only := false
		for _, p := range from {
			var installed []string
			if err := retry(func() (err error) { installed, err = p.languages(); return err }); err != nil {
				// It may have the language asked for, so no other dialect will do.
				only, failed = true, &UnavailableError{Language: w, Reason: err.Error()}
				continue
			}
			for _, tag := range matching(w, installed) {
				exact := norm(tag) == norm(w)
				if only && !exact {
					continue
				}
				var e engine
				err := retry(func() (err error) { e, err = p.open(tag); return err })
				if err == nil {
					return e, tag, nil
				}
				only = only || exact
				failed = &UnavailableError{Language: tag, Reason: err.Error()}
			}
		}
		if only {
			break
		}
	}
	if failed == nil {
		asked := wanted[len(wanted)-1]
		failed = &UnavailableError{Language: asked, Reason: "no dictionary for " + asked + noDictionaryHint}
	}
	return nil, "", failed
}

// Language is the tag of the dictionary in use.
func (c *Checker) Language() string { return c.language }

// Check returns the misspelled words of text, in order.
func (c *Checker) Check(text string) ([]Range, error) {
	if len(text) > MaxText {
		return nil, ErrTooLong
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.engine == nil {
		return nil, ErrClosed
	}
	// Offsets must count in the caller's string, so bad bytes are blanked one
	// for one rather than replaced.
	found, err := c.engine.check(blankInvalid(text))
	if err != nil {
		return nil, err
	}
	if c.capitals == nil {
		c.capitals = make(map[string]bool, len(c.words)+len(c.ignored))
		for _, set := range []map[string]bool{c.words, c.ignored} {
			for w := range set {
				c.capitals[strings.ToUpper(w)] = true
			}
		}
	}
	return slices.DeleteFunc(found, func(r Range) bool {
		w := text[r.Start:r.End]
		return c.capitals[w] || covered(c.words, w) || covered(c.ignored, w)
	}), nil
}

func blankInvalid(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	b := []byte(s)
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && n == 1 {
			b[i] = ' '
		}
		i += n
	}
	return string(b)
}

// covered reports whether words holds w as typed, or w is the capitalised
// form of an all-lowercase entry. Every entry also covers its all-capital
// form, which the caller looks up.
func covered(words map[string]bool, w string) bool {
	if words[w] {
		return true
	}
	lower := strings.ToLower(w)
	first, n := utf8.DecodeRuneInString(w)
	return words[lower] && unicode.IsUpper(first) && w[n:] == lower[utf8.RuneLen(unicode.ToLower(first)):]
}

// Suggest returns up to max corrections of word, the likeliest first, 32 at
// the most.
func (c *Checker) Suggest(word string, max int) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.engine == nil {
		return nil, ErrClosed
	}
	if max = min(max, maxSuggestions); max <= 0 || validWord(word) != nil {
		return nil, nil
	}
	s, err := c.engine.suggest(word, max)
	return s[:min(len(s), max)], err
}

func validWord(w string) error {
	if !utf8.ValidString(w) || utf8.RuneCountInString(w) > maxWordRunes || strings.ContainsFunc(w, unicode.IsSpace) ||
		strings.ContainsFunc(w, unicode.IsControl) || !strings.ContainsFunc(w, unicode.IsLetter) {
		return ErrInvalidWord
	}
	return nil
}

// Add accepts word from now on and saves it in the word list, if there is one.
func (c *Checker) Add(word string) error { return c.change(word, true) }

// Remove takes back a word given to [Checker.Add] or [Checker.Ignore].
func (c *Checker) Remove(word string) error { return c.change(word, false) }

func (c *Checker) change(word string, add bool) error {
	if err := validWord(word); err != nil {
		return err
	}
	c.mu.Lock()
	if c.engine == nil {
		c.mu.Unlock()
		return ErrClosed
	}
	if add && len(c.words) >= maxListWords {
		c.mu.Unlock()
		return errors.New("spelling: the word list is full")
	}
	c.capitals = nil
	if add {
		c.words[word] = true
	} else {
		delete(c.words, word)
		delete(c.ignored, word)
	}
	err := writeList(c.list, c.words)
	handlers := c.onChange
	c.mu.Unlock()
	for _, fn := range handlers {
		fn()
	}
	return err
}

// Ignore accepts word for as long as this checker lives.
func (c *Checker) Ignore(word string) error {
	if err := validWord(word); err != nil {
		return err
	}
	c.mu.Lock()
	if c.engine == nil {
		c.mu.Unlock()
		return ErrClosed
	}
	c.ignored[word] = true
	c.capitals = nil
	handlers := c.onChange
	c.mu.Unlock()
	for _, fn := range handlers {
		fn()
	}
	return nil
}

// Words returns the added words, sorted.
func (c *Checker) Words() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return sorted(c.words)
}

// OnChange calls fn after each [Checker.Add], [Checker.Remove] and
// [Checker.Ignore], on the goroutine that made it, so that text can be checked
// again.
func (c *Checker) OnChange(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onChange = append(slices.Clip(c.onChange), fn)
}

// Close releases the checker. It is safe to call twice.
func (c *Checker) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.engine != nil {
		c.engine.close()
		c.engine = nil
	}
	return nil
}

func sorted(words map[string]bool) []string {
	out := make([]string, 0, len(words))
	for w := range words {
		out = append(out, w)
	}
	slices.Sort(out)
	return out
}

func readList(path string) (map[string]bool, error) {
	words := map[string]bool{}
	if path == "" {
		return words, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return words, nil
	}
	if err != nil {
		return nil, fmt.Errorf("spelling: word list: %w", err)
	}
	defer f.Close()
	s := bufio.NewScanner(io.LimitReader(f, maxListBytes))
	for s.Scan() && len(words) < maxListWords {
		if w := strings.TrimSpace(s.Text()); validWord(w) == nil {
			words[w] = true
		}
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("spelling: word list: %w", err)
	}
	return words, nil
}

// writeList replaces the file in one step, so that a crash leaves the old
// list or the new one.
func writeList(path string, words map[string]bool) error {
	if path == "" {
		return nil
	}
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err != nil {
		return fmt.Errorf("spelling: word list: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".words-*")
	if err != nil {
		return fmt.Errorf("spelling: word list: %w", err)
	}
	defer os.Remove(f.Name()) // fails harmlessly after the rename
	var b strings.Builder
	for _, w := range sorted(words) {
		b.WriteString(w + "\n")
	}
	_, err = f.WriteString(b.String())
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("spelling: word list: %w", err)
	}
	return nil
}

// matching lists the installed tags that serve a language tag, best first: the
// tag itself, the bare language, the language's own country (and en-US for
// English), then any other country.
func matching(tag string, installed []string) []string {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "_")) }
	want := norm(tag)
	primary, _, _ := strings.Cut(want, "_")
	rank := func(name string) int {
		n := norm(name)
		p, region, _ := strings.Cut(n, "_")
		switch {
		case n == want:
			return 0
		case n == primary:
			return 1
		case p != primary:
			return -1
		case region == p || p == "en" && region == "us":
			return 2
		}
		return 3
	}
	var out []string
	for _, n := range installed {
		if rank(n) >= 0 {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return out
}
