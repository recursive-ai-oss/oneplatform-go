package shell

import (
	"slices"
	"testing"
)

func TestExecArgs(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{`/usr/bin/notes --minimized`, []string{"/usr/bin/notes", "--minimized"}},
		{`"/Apps/My Notes"  "a \"b\" \\c" ""`, []string{"/Apps/My Notes", `a "b" \c`, ""}},
		{`n 100%% %U --x="y z"`, []string{"n", "100%", "--x=y z"}},
	} {
		if got, err := execArgs(c.line); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("execArgs(%q) = %q, %v; want %q", c.line, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "   ", `"open`, "a\nb", "%U"} {
		if got, err := execArgs(bad); err == nil {
			t.Errorf("execArgs(%q) = %q, want an error", bad, got)
		}
	}
}

func FuzzExecArgs(f *testing.F) {
	f.Add(`"a b" c%%`)
	f.Fuzz(func(t *testing.T, s string) {
		if args, err := execArgs(s); err == nil && len(args) == 0 {
			t.Fatalf("%q: no arguments and no error", s)
		}
	})
}
