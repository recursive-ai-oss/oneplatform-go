package actions

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// FileHeader is the first line of a bindings file. The file then holds one
// line per action whose bindings differ from the declared ones:
// "name = binding | binding", each binding in the spelling of
// [Binding.String]. Blank lines and lines starting with # are ignored.
const FileHeader = "oneplatform-bindings 1"

// MaxFileSize is the largest bindings text [Map.LoadText] and [Map.Load]
// accept: 64 KiB.
const MaxFileSize = 64 << 10

// maxProblems bounds the problems one load reports.
const maxProblems = 100

// LoadResult is what loading bindings did.
type LoadResult struct {
	// Applied is how many action lines were applied.
	Applied int
	// Problems has one message per rejected line; it is empty when the whole
	// text was understood.
	Problems []string
}

// ToText writes the bindings that differ from the declared ones as text, one
// line per changed action in declaration order. The same state gives the same
// text.
func (m *Map) ToText() string {
	var b strings.Builder
	b.WriteString(FileHeader)
	b.WriteByte('\n')
	for _, a := range m.actions {
		if a.IsDefault() {
			continue
		}
		b.WriteString(a.name)
		b.WriteString(" =")
		for i, bd := range a.bindings {
			if i > 0 {
				b.WriteString(" |")
			}
			b.WriteByte(' ')
			b.WriteString(bd.String())
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// LoadText resets every action to its declared bindings, then applies a
// bindings text. Lines for unknown actions or with bindings the action cannot
// take are skipped and reported in the result; bad input is never an error.
// Text over [MaxFileSize] is rejected whole, changing nothing.
func (m *Map) LoadText(text string) LoadResult {
	if len(text) > MaxFileSize {
		return LoadResult{Problems: []string{fmt.Sprintf("bindings text is %d bytes, over the %d byte limit", len(text), MaxFileSize)}}
	}
	m.ResetAll()
	var res LoadResult
	problem := func(line int, format string, args ...any) {
		if len(res.Problems) < maxProblems {
			res.Problems = append(res.Problems, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
		}
	}
	for i, raw := range strings.Split(text, "\n") {
		n := i + 1
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' {
			continue
		}
		if strings.HasPrefix(line, "oneplatform-bindings") {
			if line != FileHeader {
				problem(n, "unsupported header %q; expected %q", truncate(line), FileHeader)
				return res
			}
			continue
		}
		name, rest, ok := strings.Cut(line, "=")
		name, rest = strings.TrimSpace(name), strings.TrimSpace(rest)
		if !ok {
			problem(n, "not a binding line (want \"action = binding | binding\"): %q", truncate(line))
			continue
		}
		a, found := m.byName[name]
		if !found {
			problem(n, "no action named %q", truncate(name))
			continue
		}
		var bs []Binding
		bad := false
		if rest != "" {
			for _, part := range strings.Split(rest, "|") {
				b, err := ParseBinding(strings.TrimSpace(part))
				if err != nil {
					problem(n, "%v", err)
					bad = true
					break
				}
				if !shapeFits(a.kind, b) {
					problem(n, "%s action %q cannot take %s", a.kind, name, b)
					bad = true
					break
				}
				bs = append(bs, b)
			}
		}
		if bad {
			continue
		}
		if len(bs) > MaxBindings {
			problem(n, "%q has more than %d bindings", name, MaxBindings)
			continue
		}
		a.bindings = bs
		res.Applied++
	}
	return res
}

func truncate(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

// Save writes [Map.ToText] to a file, creating the folder, through a
// temporary file so a crash never leaves half a file. [DefaultPath] gives the
// usual place.
func (m *Map) Save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".bindings-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = io.WriteString(f, m.ToText())
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Load reads a bindings file as [Map.LoadText] does. A missing file is not an
// error: the declared bindings stay and the result is empty. Only I/O trouble
// other than a missing file is returned.
func (m *Map) Load(path string) (LoadResult, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return LoadResult{}, nil
	}
	if err != nil {
		return LoadResult{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return LoadResult{}, err
	}
	return m.LoadText(string(data)), nil
}

// DefaultPath returns a per-user bindings file for an app: bindings.txt in a
// folder named after the app under the user's local data folder
// ($XDG_DATA_HOME or ~/.local/share on Linux, %LocalAppData% on Windows,
// ~/Library/Application Support on macOS). The name must be one plain folder
// name.
func DefaultPath(app string) (string, error) {
	if app == "" || app == "." || app == ".." || strings.ContainsAny(app, `/\`+"\x00") {
		return "", fmt.Errorf("%w: app name %q is not a folder name", ErrInvalidName, app)
	}
	var base string
	switch runtime.GOOS {
	case "windows":
		base = os.Getenv("LocalAppData")
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, "Library", "Application Support")
		}
	default:
		base = os.Getenv("XDG_DATA_HOME")
		if base == "" || !filepath.IsAbs(base) {
			if home, err := os.UserHomeDir(); err == nil {
				base = filepath.Join(home, ".local", "share")
			}
		}
	}
	if base == "" {
		return "", errors.New("actions: cannot find the user's data folder")
	}
	return filepath.Join(base, app, "bindings.txt"), nil
}
