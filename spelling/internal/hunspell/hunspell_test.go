package hunspell

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const testAff = `SET UTF-8
TRY esianrtolcdugmphbyfvkwzXJQ
ICONV 1
ICONV ’ '
REP 1
REP f ph
SFX S Y 2
SFX S 0 s [^sy]
SFX S y ies [^aeiou]y
PFX U Y 1
PFX U 0 un .
NOSUGGEST !
`

const testDic = `8
test/SU
this
is
a
berry/S
phone
don't
ass/!
`

func load(t testing.TB) *Dictionary {
	d, err := Parse(strings.NewReader(testAff), strings.NewReader(testDic))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCheck(t *testing.T) {
	d := load(t)
	for _, w := range []string{"test", "Test", "TEST", "tests", "untest", "untests", "berries", "don’t", "this-is", "a"} {
		if !d.Check(w) {
			t.Errorf("Check(%q) = false", w)
		}
	}
	for _, w := range []string{"tset", "Thiss", "berrys", "unphone", "tEst"} {
		if d.Check(w) {
			t.Errorf("Check(%q) = true", w)
		}
	}
	d.Add("tset")
	if !d.Check("tset") {
		t.Error("an added word is right")
	}
}

func TestSuggest(t *testing.T) {
	d := load(t)
	for word, want := range map[string]string{"tset": "test", "Thiss": "This", "fone": "phone"} {
		if got := d.Suggest(word, 5); !slices.Contains(got, want) {
			t.Errorf("Suggest(%q) = %q, want %q", word, got, want)
		}
	}
	if got := d.Suggest("as", 5); slices.Contains(got, "ass") {
		t.Errorf("a word marked NOSUGGEST was offered: %q", got)
	}
}

func TestCompound(t *testing.T) {
	d, err := Parse(strings.NewReader("COMPOUNDFLAG C\nCOMPOUNDMIN 1\n"), strings.NewReader("2\na/C\nfoot/C\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !d.Check("footafoot") || d.Check("footx") {
		t.Error("compound")
	}
	// Every split of this word is a dead end: it must not be tried one by one.
	if d.Check(strings.Repeat("a", 63) + "b") {
		t.Error("a word with an unlisted end")
	}
}

func TestNotADictionary(t *testing.T) {
	if _, err := Parse(strings.NewReader("SET KOI8-R"), strings.NewReader("1\na")); !errors.Is(err, ErrDictionary) {
		t.Errorf("encoding: %v", err)
	}
	if _, err := Parse(strings.NewReader(""), strings.NewReader("")); !errors.Is(err, ErrDictionary) {
		t.Errorf("empty: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(testAff, testDic, "tests")
	f.Add("FLAG num\nAF 1\nAF 1,2\nSFX 1 Y 1\nSFX 1 0 0/1 [", "1\nx/1", "x")
	f.Add("COMPOUNDFLAG C\nCOMPOUNDMIN 1", "1\na/C", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab")
	f.Fuzz(func(t *testing.T, aff, dic, word string) {
		d, err := Parse(strings.NewReader(aff), strings.NewReader(dic))
		if err != nil {
			return
		}
		d.Check(word)
		d.Suggest(word, 5)
	})
}
