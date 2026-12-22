package shell

import (
	"errors"
	"strings"
)

// execArgs splits an [Autostart.Exec] command line by the Desktop Entry
// rules ("The Exec key"): arguments are separated by spaces, a quoted argument
// may hold them with \" \` \$ and \\ escaped, and "%%" is a percent sign.
// Field codes stand for nothing at login and are dropped.
func execArgs(line string) ([]string, error) {
	var (
		args          []string
		b             strings.Builder
		quoted, began bool
	)
	end := func() {
		if began {
			args = append(args, b.String())
		}
		b.Reset()
		began = false
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == 0 || c == '\n' || c == '\r':
			return nil, errors.New("shell: autostart command holds a control character")
		case c == '"':
			quoted, began = !quoted, true
		case quoted && c == '\\' && i+1 < len(line) && strings.IndexByte("\"`$\\", line[i+1]) >= 0:
			i++
			b.WriteByte(line[i])
		case !quoted && (c == ' ' || c == '\t'):
			end()
		case c == '%' && i+1 < len(line):
			i++
			if line[i] == '%' {
				b.WriteByte('%')
				began = true
			}
		default:
			b.WriteByte(c)
			began = true
		}
	}
	if quoted {
		return nil, errors.New("shell: autostart command has an unclosed quote")
	}
	end()
	if len(args) == 0 {
		return nil, errors.New("shell: autostart needs a command")
	}
	return args, nil
}
