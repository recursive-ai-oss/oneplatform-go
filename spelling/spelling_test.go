package spelling_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/spelling"
)

func dictionary(t testing.TB, dir string) string {
	for name, text := range map[string]string{"en_US.aff": "SET UTF-8\nTRY esianrtolcdugmphbyfvkw\n", "en_US.dic": "4\nhello\nworld\ndon't\nsee\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func ExampleChecker() {
	dir, _ := os.MkdirTemp("", "spelling")
	defer os.RemoveAll(dir)
	os.WriteFile(filepath.Join(dir, "en_US.aff"), []byte("SET UTF-8\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "en_US.dic"), []byte("2\nhello\nworld\n"), 0o600)

	// Without WithDictionaryDirs the system's checker is used.
	c, err := spelling.New(spelling.WithLanguage("en-US"), spelling.WithDictionaryDirs(dir))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer c.Close()
	text := "hello wrold"
	bad, _ := c.Check(text)
	for _, r := range bad {
		fmt.Println(text[r.Start:r.End])
	}
	// Output: wrold
}

func TestCheckerWordsAndList(t *testing.T) {
	dir := dictionary(t, t.TempDir())
	list := filepath.Join(t.TempDir(), "sub", "words.txt")
	open := func() *spelling.Checker {
		c, err := spelling.New(spelling.WithLanguage("en"), spelling.WithDictionaryDirs(dir), spelling.WithWordList(list))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	misspelled := func(c *spelling.Checker, text string) (out []string) {
		found, err := c.Check(text)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range found {
			out = append(out, text[r.Start:r.End])
		}
		return out
	}
	c := open()
	// Digits, addresses and punctuation are not words; an invalid byte must
	// not shift the offsets behind it.
	if got := misspelled(c, "(hello) don't see. x86 a_b https://zzz.example me@zzz.org \xff wrold, Zzz ZZZ"); !slices.Equal(got, []string{"wrold", "Zzz", "ZZZ"}) {
		t.Errorf("misspelled %q", got)
	}
	if err := c.Add("zzz"); err != nil {
		t.Fatal(err)
	}
	if got := misspelled(open(), "zzz Zzz ZZZ zZz"); !slices.Equal(got, []string{"zZz"}) {
		t.Errorf("after Add: %q", got)
	}
	if err := c.Add("two words"); !errors.Is(err, spelling.ErrInvalidWord) {
		t.Errorf("two words: %v", err)
	}
	_, err := spelling.New(spelling.WithLanguage("de-DE"), spelling.WithDictionaryDirs(dir))
	var u *spelling.UnavailableError
	if !errors.As(err, &u) || u.Language != "de-DE" || !errors.Is(err, spelling.ErrUnavailable) {
		t.Errorf("de-DE: %v", err)
	}
}
