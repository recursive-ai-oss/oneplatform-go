package shell

import (
	"testing"
)

func TestFileURIPath(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"file:///tmp/a.txt", "/tmp/a.txt", true},
		{"file:///tmp/caf%C3%A9%20%E2%9C%93.txt", "/tmp/café ✓.txt", true},
		{"file://localhost/tmp/a", "/tmp/a", true},
		{"file://remote/tmp/a", "", false},
		{"https://example.org/a", "", false},
		{"file:", "", false},
		{"file:///tmp/%zz", "", false},
	} {
		got, ok := FileURIPath(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("FileURIPath(%q) = %q, %v", c.in, got, ok)
		}
	}
}

func TestValidateURL(t *testing.T) {
	good := []string{"https://example.org/a%20b?q=1#f", "http://example.org", "HTTPS://Example.org", "mailto:a@example.org", "tel:+15551234"}
	bad := []string{"", " ", "ftp://example.org/f", "file:///etc/passwd", "javascript:alert(1)", "data:text/plain,x", "ssh://h", "example.org",
		"example.org:8080", "/tmp/x", "//example.org", "http://", ":", "http://exa mple.org", "not a url", "mailto:", "tel:"}
	for _, s := range good {
		if err := ValidateURL(s); err != nil {
			t.Errorf("ValidateURL(%q) = %v", s, err)
		}
	}
	for _, s := range bad {
		if err := ValidateURL(s); err == nil {
			t.Errorf("ValidateURL(%q) accepted", s)
		}
	}
}

func TestPortalTrigger(t *testing.T) {
	for in, want := range map[string]string{
		"Ctrl+Alt+K": "CTRL+ALT+k", "CTRL+ALT+k": "CTRL+ALT+k", "Super+Print": "LOGO+Print", "NUM+a": "NUM+a",
		"Ctrl+PageUp": "CTRL+Page_Up", "XF86AudioPlay": "XF86AudioPlay", "CTRL+KP_5": "CTRL+KP_5",
	} {
		if got := portalTrigger(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func BenchmarkTrayPropertyRead(b *testing.B) {
	t := &Tray{opts: TrayOptions{ID: "app", Title: "App", IconName: "x", Tooltip: Tooltip{Title: "a", Text: "b"}}}
	get := t.get(func(o *TrayOptions) any { return o.Title })
	b.ReportAllocs()
	for b.Loop() {
		if v, _ := get(); v != "App" {
			b.Fatal(v)
		}
	}
}
