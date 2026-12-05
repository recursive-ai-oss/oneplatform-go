package dbus

import (
	"strconv"
	"strings"
)

// ArgKind selects how an [ArgMatch] compares a string argument.
type ArgKind uint8

const (
	// ArgString matches when the argument equals the value (argN).
	ArgString ArgKind = iota
	// ArgPath matches when the argument and the value are equal, or one is
	// a path prefix ending in "/" of the other (argNpath).
	ArgPath
	// ArgNamespace matches a name equal to the value or below it, split at
	// a dot (arg0namespace; the specification allows it for argument 0).
	ArgNamespace
)

// ArgMatch restricts a [MatchRule] to messages whose argument Index is a
// string (or object path) with the given Value.
type ArgMatch struct {
	// Index is the zero-based argument position, 0 to 63.
	Index int
	// Value is the string to compare with.
	Value string
	// Kind chooses the comparison.
	Kind ArgKind
}

// MatchRule selects messages, as the bus's AddMatch does (specification,
// Match Rules). The zero value matches every signal. Empty string fields do
// not restrict.
type MatchRule struct {
	// Type is the message type to match; the zero value means signal, the
	// type nearly every rule wants. Set AnyType to match all types.
	Type MessageType
	// AnyType drops the type restriction.
	AnyType bool
	// Sender is a unique or well-known name. Matches compares it only for
	// unique names, since the bus resolves well-known ones.
	Sender string
	// Interface is compared for equality.
	Interface string
	// Member is compared for equality.
	Member string
	// Path is compared for equality.
	Path ObjectPath
	// PathNamespace matches the path itself and every path below it.
	PathNamespace ObjectPath
	// Destination is a unique or well-known name; compared for unique names
	// only, as Sender.
	Destination string
	// Args restricts string arguments.
	Args []ArgMatch
}

func (r MatchRule) effectiveType() MessageType {
	if r.Type == 0 {
		return TypeSignal
	}
	return r.Type
}

// String formats the rule as AddMatch takes it: comma-separated key='value'
// pairs, a single quote inside a value written '\”.
func (r MatchRule) String() string {
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"='"+strings.ReplaceAll(v, "'", `'\''`)+"'")
		}
	}
	if !r.AnyType {
		add("type", r.effectiveType().String())
	}
	add("sender", r.Sender)
	add("interface", r.Interface)
	add("member", r.Member)
	add("path", string(r.Path))
	add("path_namespace", string(r.PathNamespace))
	add("destination", r.Destination)
	for _, a := range r.Args {
		key := "arg" + strconv.Itoa(a.Index)
		switch a.Kind {
		case ArgPath:
			key += "path"
		case ArgNamespace:
			key += "namespace"
		}
		add(key, a.Value)
		if a.Value == "" {
			parts = append(parts, key+"=''")
		}
	}
	return strings.Join(parts, ",")
}

// validate rejects rules the bus would refuse, so the failure names the field.
func (r MatchRule) validate() error {
	if r.Sender != "" && !ValidBusName(r.Sender) {
		return invalid("match rule sender %q is not a bus name", r.Sender)
	}
	if r.Interface != "" && !ValidInterfaceName(r.Interface) {
		return invalid("match rule interface %q is not an interface name", r.Interface)
	}
	if r.Member != "" && !ValidMemberName(r.Member) {
		return invalid("match rule member %q is not a member name", r.Member)
	}
	if r.Path != "" && !r.Path.Valid() || r.PathNamespace != "" && !r.PathNamespace.Valid() {
		return invalid("match rule path is not an object path")
	}
	if r.Path != "" && r.PathNamespace != "" {
		return invalid("match rule has both path and path_namespace")
	}
	for _, a := range r.Args {
		if a.Index < 0 || a.Index > 63 {
			return invalid("match rule argument index %d is outside 0..63", a.Index)
		}
	}
	return nil
}

// Matches reports whether m satisfies the rule. Sender and Destination are
// compared only when they are unique names (":1.42"): a well-known name in the
// rule is resolved by the bus, which this function cannot do, so it never
// excludes a message.
func (r MatchRule) Matches(m *Message) bool {
	if !r.AnyType && m.Type != r.effectiveType() {
		return false
	}
	if strings.HasPrefix(r.Sender, ":") && m.Sender != r.Sender {
		return false
	}
	if strings.HasPrefix(r.Destination, ":") && m.Destination != r.Destination {
		return false
	}
	if r.Interface != "" && m.Interface != r.Interface {
		return false
	}
	if r.Member != "" && m.Member != r.Member {
		return false
	}
	if r.Path != "" && m.Path != r.Path {
		return false
	}
	if ns := string(r.PathNamespace); ns != "" {
		p := string(m.Path)
		if ns != "/" && p != ns && !strings.HasPrefix(p, ns+"/") {
			return false
		}
	}
	for _, a := range r.Args {
		if a.Index >= len(m.Body) {
			return false
		}
		var s string
		switch v := m.Body[a.Index].(type) {
		case string:
			s = v
		case ObjectPath:
			if a.Kind != ArgPath && a.Kind != ArgString {
				return false
			}
			s = string(v)
		default:
			return false
		}
		switch a.Kind {
		case ArgString:
			if s != a.Value {
				return false
			}
		case ArgPath:
			if !(s == a.Value || strings.HasSuffix(s, "/") && strings.HasPrefix(a.Value, s) ||
				strings.HasSuffix(a.Value, "/") && strings.HasPrefix(s, a.Value)) {
				return false
			}
		case ArgNamespace:
			if s != a.Value && !strings.HasPrefix(s, a.Value+".") {
				return false
			}
		}
	}
	return true
}
