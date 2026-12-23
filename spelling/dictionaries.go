package spelling

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/spelling/internal/hunspell"
)

// dictionaries provides the Hunspell dictionaries found in some folders.
type dictionaries []string

// installed is the folders of the Hunspell dictionaries installed on the
// system. A web page, Android and iOS have none a program can read.
func installed() dictionaries {
	if runtime.GOOS == "js" || runtime.GOOS == "ios" || runtime.GOOS == "android" {
		return nil
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" && runtime.GOOS != "windows" {
		if home, err := os.UserHomeDir(); err == nil {
			data = filepath.Join(home, ".local/share")
		}
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	var out dictionaries
	for _, d := range append([]string{data}, filepath.SplitList(dirs)...) {
		if d != "" {
			out = append(out, filepath.Join(d, "hunspell"), filepath.Join(d, "myspell"), filepath.Join(d, "myspell", "dicts"))
		}
	}
	return out
}

// files maps a language tag to the path of its dictionary, without extension.
// The first folder that has a language wins.
func (d dictionaries) files() map[string]string {
	out := map[string]string{}
	for _, dir := range d {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name, ok := strings.CutSuffix(e.Name(), ".dic")
			tag := strings.ReplaceAll(name, "_", "-")
			if !ok || out[tag] != "" {
				continue
			}
			base := filepath.Join(dir, name)
			if _, err := os.Stat(base + ".aff"); err == nil {
				out[tag] = base
			}
		}
	}
	return out
}

func (d dictionaries) languages() ([]string, error) {
	var out []string
	for tag := range d.files() {
		out = append(out, tag)
	}
	return out, nil
}

func (d dictionaries) open(tag string) (engine, error) {
	base := d.files()[tag]
	aff, err := os.Open(base + ".aff")
	if err != nil {
		return nil, err
	}
	defer aff.Close()
	dic, err := os.Open(base + ".dic")
	if err != nil {
		return nil, err
	}
	defer dic.Close()
	dict, err := hunspell.Parse(aff, dic)
	if err != nil {
		return nil, err
	}
	return dictionary{dict}, nil
}

type dictionary struct{ d *hunspell.Dictionary }

func (e dictionary) check(text string) ([]Range, error) {
	var out []Range
	for r := range words(text) {
		if !e.d.Check(text[r.Start:r.End]) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (e dictionary) suggest(word string, max int) ([]string, error) {
	return e.d.Suggest(word, max), nil
}

func (dictionary) close() {}

// words yields the words of a text that are worth checking: runs of letters
// and marks, joined across an apostrophe, full stop or hyphen between letters
// (UAX #29, word boundaries). Runs with digits or underscores, web and mail
// addresses and words over 64 characters are left out.
func words(text string) func(func(Range) bool) {
	return func(yield func(Range) bool) {
		for start := 0; start < len(text); {
			r, n := utf8.DecodeRuneInString(text[start:])
			if unicode.IsSpace(r) {
				start += n
				continue
			}
			end := strings.IndexFunc(text[start:], unicode.IsSpace)
			if end < 0 {
				end = len(text) - start
			}
			if !address(text[start:start+end]) && !wordsOf(text[:start+end], start, yield) {
				return
			}
			start += end
		}
	}
}

func address(s string) bool {
	s = strings.TrimLeft(s, "(<[\"'")
	at := strings.IndexByte(s, '@')
	return strings.Contains(s, "://") || strings.HasPrefix(s, "www.") || at > 0 && strings.Contains(s[at:], ".")
}

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '_'
}

func wordsOf(text string, start int, yield func(Range) bool) bool {
	for i := start; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		if !wordRune(r) {
			i += n
			continue
		}
		end, runes, skip := i, 0, false
		letter := false
		for end < len(text) {
			r, n := utf8.DecodeRuneInString(text[end:])
			if !wordRune(r) {
				if r != '\'' && r != '’' && r != '.' && r != '-' {
					break
				}
				if next, _ := utf8.DecodeRuneInString(text[end+n:]); !wordRune(next) {
					break
				}
			}
			skip = skip || unicode.IsDigit(r) || r == '_'
			letter = letter || unicode.IsLetter(r)
			end += n
			runes++
		}
		if letter && !skip && runes <= maxWordRunes && !yield(Range{i, end}) {
			return false
		}
		i = end
	}
	return true
}
