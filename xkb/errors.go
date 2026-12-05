package xkb

import (
	"errors"
	"fmt"
)

// ErrMalformed is matched by every error [Parse] returns for keymap text it
// refuses, whether the text is syntactically wrong, semantically invalid or
// beyond the package's limits.
var ErrMalformed = errors.New("xkb: malformed keymap")

// ParseError locates a problem in keymap text. It satisfies
// errors.Is(err, [ErrMalformed]).
type ParseError struct {
	// Line and Col are 1-based; both are 0 when the problem is not tied to
	// a place in the text.
	Line, Col int
	// Msg says what is wrong.
	Msg string
}

// Error returns "xkb: line:col: message".
func (e *ParseError) Error() string {
	if e.Line == 0 {
		return "xkb: " + e.Msg
	}
	return fmt.Sprintf("xkb: %d:%d: %s", e.Line, e.Col, e.Msg)
}

// Is reports whether target is [ErrMalformed].
func (e *ParseError) Is(target error) bool { return target == ErrMalformed }

// Limits on untrusted keymap text. Real keymaps are far below all of them.
const (
	maxInput      = 4 << 20 // bytes of keymap text
	maxDepth      = 32      // nesting of braces, brackets and parentheses
	maxString     = 4096    // bytes in one string literal
	maxKeyName    = 32      // bytes in <NAME>
	maxKeycode    = 0x3fff  // largest keycode
	maxTypes      = 256     // key types
	maxEntries    = 256     // map and preserve entries per type
	maxLevels     = 64      // levels per type and per group of a key
	maxGroups     = 32      // layouts
	maxInterprets = 4096    // interpret statements
	maxVMods      = 24      // virtual modifiers
	maxAliases    = 4096    // key aliases
	maxLevelSyms  = 16      // keysyms in one level
)
