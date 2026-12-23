package dbus

// Limits from the specification (Message Protocol, Type System and Marshaling).
const (
	// MaxSignatureLength is the longest signature, in bytes.
	MaxSignatureLength = 255
	// MaxNesting is the deepest nesting of arrays, and separately of
	// structures (a dictionary entry counts as a structure).
	MaxNesting = 32
	// MaxDepth is the deepest nesting of containers and variants in a value.
	MaxDepth = 64
	// MaxArrayLength is the longest array, in bytes of its elements.
	MaxArrayLength = 1 << 26
	// MaxMessageLength is the longest message, in bytes.
	MaxMessageLength = 1 << 27
)

// Signature is a D-Bus type signature: a sequence of complete types such as
// "a{sv}" or "ius". The zero value is the empty signature, valid for a message
// without a body.
type Signature string

// Validate reports whether s is a valid signature: at most 255 bytes, known
// type codes only, arrays and structures closed and non-empty, dictionary
// entries only as array elements with a basic key type and exactly one value,
// and nesting within the limits. The error wraps [ErrMalformed].
func (s Signature) Validate() error {
	if len(s) > MaxSignatureLength {
		return malformed("signature of %d bytes exceeds %d", len(s), MaxSignatureLength)
	}
	for i := 0; i < len(s); {
		n, err := sigComplete(string(s), i, 0, 0)
		if err != nil {
			return err
		}
		i += n
	}
	return nil
}

// Split returns the complete types of s in order. s must be valid.
func (s Signature) Split() ([]Signature, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	var out []Signature
	for i := 0; i < len(s); {
		n := skipType(string(s), i)
		out = append(out, s[i:i+n])
		i += n
	}
	return out, nil
}

// IsSingle reports whether s is exactly one valid complete type.
func (s Signature) IsSingle() bool {
	if s == "" || s.Validate() != nil {
		return false
	}
	return skipType(string(s), 0) == len(s)
}

func isBasic(c byte) bool {
	switch c {
	case 'y', 'b', 'n', 'q', 'i', 'u', 'x', 't', 'd', 's', 'o', 'g', 'h':
		return true
	}
	return false
}

// sigComplete validates the complete type starting at s[i] and returns its length.
func sigComplete(s string, i, arr, st int) (int, error) {
	if i >= len(s) {
		return 0, malformed("signature %q ends inside a type", s)
	}
	c := s[i]
	switch {
	case isBasic(c) || c == 'v':
		return 1, nil
	case c == 'a':
		if arr >= MaxNesting {
			return 0, malformed("signature %q nests arrays deeper than %d", s, MaxNesting)
		}
		if i+1 < len(s) && s[i+1] == '{' {
			if st >= MaxNesting {
				return 0, malformed("signature %q nests structures deeper than %d", s, MaxNesting)
			}
			j := i + 2
			if j >= len(s) || !isBasic(s[j]) {
				return 0, malformed("signature %q: dictionary key is not a basic type", s)
			}
			j++
			n, err := sigComplete(s, j, arr+1, st+1)
			if err != nil {
				return 0, err
			}
			j += n
			if j >= len(s) || s[j] != '}' {
				return 0, malformed("signature %q: dictionary entry must have exactly a key and a value", s)
			}
			return j + 1 - i, nil
		}
		n, err := sigComplete(s, i+1, arr+1, st)
		if err != nil {
			return 0, err
		}
		return 1 + n, nil
	case c == '(':
		if st >= MaxNesting {
			return 0, malformed("signature %q nests structures deeper than %d", s, MaxNesting)
		}
		j := i + 1
		if j < len(s) && s[j] == ')' {
			return 0, malformed("signature %q has an empty structure", s)
		}
		for {
			if j >= len(s) {
				return 0, malformed("signature %q has an unclosed structure", s)
			}
			if s[j] == ')' {
				return j + 1 - i, nil
			}
			n, err := sigComplete(s, j, arr, st+1)
			if err != nil {
				return 0, err
			}
			j += n
		}
	default:
		return 0, malformed("signature %q: unknown type code %q", s, c)
	}
}

// skipType returns the length of the complete type at s[i]; s must be valid.
func skipType(s string, i int) int {
	switch s[i] {
	case 'a':
		if s[i+1] == '{' {
			j := i + 3
			j += skipType(s, j)
			return j + 1 - i
		}
		return 1 + skipType(s, i+1)
	case '(':
		j := i + 1
		for s[j] != ')' {
			j += skipType(s, j)
		}
		return j + 1 - i
	}
	return 1
}

func alignOf(c byte) int {
	switch c {
	case 'y', 'g', 'v':
		return 1
	case 'n', 'q':
		return 2
	case 'x', 't', 'd', '(', '{':
		return 8
	}
	return 4
}

// String returns the signature as written on the wire.
func (s Signature) String() string { return string(s) }
