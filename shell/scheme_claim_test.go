package shell

import (
	"maps"
	"strings"
	"testing"
)

// fakeStore is a registry in memory: key, then value name. Setting a value
// creates its key and the keys above, down to the scheme's.
type fakeStore map[string]map[string]claimValue

func (f fakeStore) value(k, n string) (claimValue, bool, error) {
	v, ok := f[k][n]
	return v, ok, nil
}

func (f fakeStore) set(k, n string, v claimValue) error {
	for i := range k {
		if k[i] == '\\' && f[k[:i]] == nil {
			f[k[:i]] = map[string]claimValue{}
		}
	}
	if f[k] == nil {
		f[k] = map[string]claimValue{}
	}
	f[k][n] = v
	return nil
}

func (f fakeStore) remove(k, n string) error { delete(f[k], n); return nil }

func (f fakeStore) removeTree(k string) error {
	for at := range f {
		if at == k || strings.HasPrefix(at, k+`\`) {
			delete(f, at)
		}
	}
	return nil
}

func (f fakeStore) removeEmpty(k string) error {
	for at := range f {
		if strings.HasPrefix(at, k+`\`) {
			return nil
		}
	}
	if len(f[k]) == 0 {
		delete(f, k)
	}
	return nil
}

func (f fakeStore) clone() fakeStore {
	out := fakeStore{}
	for k, v := range f {
		out[k] = maps.Clone(v)
	}
	return out
}

func (f fakeStore) same(t *testing.T, want fakeStore) {
	t.Helper()
	if !maps.EqualFunc(f, want, maps.Equal[map[string]claimValue, map[string]claimValue]) {
		t.Errorf("registry:\n %q\nwant:\n %q", f, want)
	}
}

func TestSchemeClaimKeepsOthers(t *testing.T) {
	const key, cmd = `x`, `x\shell\open\command`
	ours := [schemeOwner]string{"URL:Ours", "", `"ours",0`, `"ours" "%1"`}
	// Another program's registration, with values this package never writes.
	foreign := fakeStore{}
	foreign.set(key, "", claimString("URL:Theirs"))
	foreign.set(key, "URL Protocol", claimString(""))
	foreign.set(key, "Extra", claimString("1"))
	foreign.set(key+`\DefaultIcon`, "", claimValue{2, "%theirs%"})
	foreign.set(cmd, "", claimString(`"theirs" "%1"`))
	foreign.set(cmd, "DelegateExecute", claimString("{id}"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	for name, before := range map[string]fakeStore{"over another": foreign, "over nothing": {}} {
		t.Run(name, func(t *testing.T) {
			f := before.clone()
			must(claimScheme(f, key, "a", ours))
			moved := ours
			moved[schemeCommand] = `"moved" "%1"`
			must(claimScheme(f, key, "a", moved)) // a later start, after an update
			must(releaseScheme(f, key, "b"))
			if v := f[cmd][""]; v != claimString(moved[schemeCommand]) {
				t.Fatalf("another application's release changed the command: %q", v)
			}
			must(releaseScheme(f, key, "a"))
			f.same(t, before)
		})
	}

	t.Run("taken over afterwards", func(t *testing.T) {
		f := fakeStore{}
		must(claimScheme(f, key, "a", ours))
		// Another program writes its command and leaves the rest, the mark too.
		f.set(cmd, "", claimString(`"later" "%1"`))
		want := f.clone()
		delete(want, key+previousKey+"a")
		delete(want[key], ownerValue)
		must(releaseScheme(f, key, "a"))
		f.same(t, want)
		// Registering again after a takeover keeps the newcomer's.
		must(claimScheme(f, key, "a", ours))
		f.set(cmd, "", claimString(`"third" "%1"`))
		must(claimScheme(f, key, "a", ours))
		must(releaseScheme(f, key, "a"))
		if f[cmd][""] != claimString(`"third" "%1"`) || f[key][ownerValue] != (claimValue{}) {
			t.Fatalf("%q", f)
		}
	})

	t.Run("written by an installer", func(t *testing.T) {
		f := fakeStore{}
		f.set(key, ownerValue, claimString("a"))
		f.set(cmd, "", claimString(`"installed" "%1"`))
		must(claimScheme(f, key, "a", ours))
		must(releaseScheme(f, key, "a"))
		f.same(t, fakeStore{})
	})
}
