package spelling

import (
	"errors"
	"strings"
	"testing"
)

// fakeProvider fails the first fail[tag] opens of a tag, and listFail
// listings; transient says whether those failures may pass.
type fakeProvider struct {
	tags      []string
	fail      map[string]int
	listFail  int
	transient bool
	opened    []string
}

func (p *fakeProvider) err() error {
	err := errors.New("HRESULT 0x800706ba")
	if p.transient {
		return transientError{err}
	}
	return err
}

func (p *fakeProvider) languages() ([]string, error) {
	if p.listFail > 0 {
		p.listFail--
		return nil, p.err()
	}
	return p.tags, nil
}

func (p *fakeProvider) open(tag string) (engine, error) {
	p.opened = append(p.opened, tag)
	if p.fail[tag] > 0 {
		p.fail[tag]--
		return nil, p.err()
	}
	return dictionary{}, nil
}

func TestOpenKeepsTheDialect(t *testing.T) {
	fake := func(fail, listFail int, transient bool, tags ...string) *fakeProvider {
		if tags == nil {
			tags = []string{"en-CA", "en-US", "en-LR"}
		}
		return &fakeProvider{tags: tags, fail: map[string]int{"en-US": fail}, listFail: listFail, transient: transient}
	}
	check := func(name string, wanted []string, want, opened string, from ...*fakeProvider) {
		t.Helper()
		var ps []provider
		for _, p := range from {
			ps = append(ps, p)
		}
		_, tag, err := open(ps, wanted)
		var u *UnavailableError
		if want == "" && (!errors.As(err, &u) || !strings.Contains(u.Reason, "0x800706ba")) || want != "" && err != nil || tag != want {
			t.Errorf("%s: %q, %v; want %q", name, tag, err, want)
		}
		if got := strings.Join(from[0].opened, " "); got != opened {
			t.Errorf("%s: opened %q, want %q", name, got, opened)
		}
	}
	us := []string{"en-US"}
	check("passing failure", us, "en-US", "en-US en-US en-US", fake(2, 0, true))
	check("lasting transient failure", us, "", "en-US en-US en-US", fake(9, 0, true))
	check("damaged", []string{"en-US", "en-CA"}, "", "en-US", fake(9, 0, false))
	check("same tag elsewhere", us, "en-US", "en-US", fake(9, 0, false), fake(0, 0, false))
	check("not installed", []string{"en-NZ"}, "en-CA", "en-CA", fake(0, 0, false, "en-LR", "en-CA"))
	check("passing list failure", us, "en-US", "en-US", fake(0, 2, true))
	check("no list, another dialect elsewhere", us, "", "", fake(0, 9, true), fake(0, 0, false, "en-GB"))
}
