// Package wlgen turns Wayland protocol XML into Go source for package
// wayland. It follows the protocol description format shipped with the
// Wayland and wayland-protocols distributions: interfaces with versioned
// requests, events and enums, and a closed set of argument types.
//
// Input is treated as untrusted: its size, element counts and every name are
// checked, and anything the generator cannot express is an error naming the
// protocol, interface and message.
package wlgen

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
)

// Limits on a protocol file.
const (
	maxInputBytes = 4 << 20
	maxInterfaces = 256
	maxMessages   = 4096 // per interface; opcodes are 16 bits wide
	maxArgs       = 64
	maxEnumItems  = 4096
)

// Protocol is one parsed XML file.
type Protocol struct {
	Name       string
	Interfaces []*Interface
}

// Interface is one protocol interface.
type Interface struct {
	Name     string
	Version  uint32
	Doc      string
	Requests []*Message
	Events   []*Message
	Enums    []*Enum
}

// Message is a request or an event.
type Message struct {
	Name       string
	Destructor bool
	Since      uint32
	Doc        string
	Args       []*Arg
}

// Arg is one message argument.
type Arg struct {
	Name      string
	Type      string // int uint fixed string object new_id array fd
	Interface string // for object and new_id
	Enum      string // "iface.enum" or "enum", for int and uint
	AllowNull bool
	Doc       string
}

// Enum is an enumeration or bitfield.
type Enum struct {
	Name     string
	Bitfield bool
	Doc      string
	Entries  []*Entry
}

// Entry is one enum value.
type Entry struct {
	Name  string
	Value uint32
	Doc   string
}

type xmlProtocol struct {
	Name       string         `xml:"name,attr"`
	Interfaces []xmlInterface `xml:"interface"`
}

type xmlDesc struct {
	Summary string `xml:"summary,attr"`
	Text    string `xml:",chardata"`
}

type xmlInterface struct {
	Name     string       `xml:"name,attr"`
	Version  string       `xml:"version,attr"`
	Desc     *xmlDesc     `xml:"description"`
	Requests []xmlMessage `xml:"request"`
	Events   []xmlMessage `xml:"event"`
	Enums    []xmlEnum    `xml:"enum"`
}

type xmlMessage struct {
	Name  string   `xml:"name,attr"`
	Type  string   `xml:"type,attr"`
	Since string   `xml:"since,attr"`
	Desc  *xmlDesc `xml:"description"`
	Args  []xmlArg `xml:"arg"`
}

type xmlArg struct {
	Name      string `xml:"name,attr"`
	Type      string `xml:"type,attr"`
	Interface string `xml:"interface,attr"`
	Enum      string `xml:"enum,attr"`
	AllowNull string `xml:"allow-null,attr"`
	Summary   string `xml:"summary,attr"`
}

type xmlEnum struct {
	Name     string     `xml:"name,attr"`
	Bitfield string     `xml:"bitfield,attr"`
	Desc     *xmlDesc   `xml:"description"`
	Entries  []xmlEntry `xml:"entry"`
}

type xmlEntry struct {
	Name    string `xml:"name,attr"`
	Value   string `xml:"value,attr"`
	Summary string `xml:"summary,attr"`
}

var identRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
var entryRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,63}$`)

// Parse reads one protocol XML file.
func Parse(r io.Reader) (*Protocol, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxInputBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxInputBytes {
		return nil, fmt.Errorf("protocol XML larger than %d bytes", maxInputBytes)
	}
	var xp xmlProtocol
	dec := xml.NewDecoder(bytesReader(data))
	dec.Entity = nil
	if err := dec.Decode(&xp); err != nil {
		return nil, fmt.Errorf("protocol XML: %w", err)
	}
	if !identRE.MatchString(xp.Name) {
		return nil, fmt.Errorf("protocol name %q is not a lower-case identifier", xp.Name)
	}
	if len(xp.Interfaces) == 0 || len(xp.Interfaces) > maxInterfaces {
		return nil, fmt.Errorf("protocol %s: %d interfaces", xp.Name, len(xp.Interfaces))
	}
	p := &Protocol{Name: xp.Name}
	seen := map[string]bool{}
	for _, xi := range xp.Interfaces {
		i, err := convInterface(&xi)
		if err != nil {
			return nil, fmt.Errorf("protocol %s: %w", xp.Name, err)
		}
		if seen[i.Name] {
			return nil, fmt.Errorf("protocol %s: interface %s declared twice", xp.Name, i.Name)
		}
		seen[i.Name] = true
		p.Interfaces = append(p.Interfaces, i)
	}
	return p, nil
}

func convInterface(xi *xmlInterface) (*Interface, error) {
	if !identRE.MatchString(xi.Name) {
		return nil, fmt.Errorf("interface name %q is not a lower-case identifier", xi.Name)
	}
	v, err := strconv.ParseUint(xi.Version, 10, 32)
	if err != nil || v == 0 {
		return nil, fmt.Errorf("interface %s: bad version %q", xi.Name, xi.Version)
	}
	i := &Interface{Name: xi.Name, Version: uint32(v), Doc: doc(xi.Desc)}
	if len(xi.Requests) > maxMessages || len(xi.Events) > maxMessages || len(xi.Enums) > maxMessages {
		return nil, fmt.Errorf("interface %s: too many messages or enums", xi.Name)
	}
	for k := range xi.Requests {
		m, err := convMessage(&xi.Requests[k], false)
		if err != nil {
			return nil, fmt.Errorf("interface %s request %s: %w", xi.Name, xi.Requests[k].Name, err)
		}
		i.Requests = append(i.Requests, m)
	}
	for k := range xi.Events {
		m, err := convMessage(&xi.Events[k], true)
		if err != nil {
			return nil, fmt.Errorf("interface %s event %s: %w", xi.Name, xi.Events[k].Name, err)
		}
		i.Events = append(i.Events, m)
	}
	for k := range xi.Enums {
		e, err := convEnum(&xi.Enums[k])
		if err != nil {
			return nil, fmt.Errorf("interface %s enum %s: %w", xi.Name, xi.Enums[k].Name, err)
		}
		i.Enums = append(i.Enums, e)
	}
	return i, nil
}

var argTypes = map[string]bool{"int": true, "uint": true, "fixed": true, "string": true, "object": true, "new_id": true, "array": true, "fd": true}

func convMessage(xm *xmlMessage, event bool) (*Message, error) {
	if !identRE.MatchString(xm.Name) {
		return nil, fmt.Errorf("name %q is not a lower-case identifier", xm.Name)
	}
	m := &Message{Name: xm.Name, Doc: doc(xm.Desc), Since: 1}
	switch xm.Type {
	case "":
	case "destructor":
		// wl_callback.done carries the attribute; it only describes the
		// object's end of life and changes nothing for the client.
		m.Destructor = !event
	default:
		return nil, fmt.Errorf("unknown message type %q", xm.Type)
	}
	if xm.Since != "" {
		s, err := strconv.ParseUint(xm.Since, 10, 32)
		if err != nil || s == 0 {
			return nil, fmt.Errorf("bad since %q", xm.Since)
		}
		m.Since = uint32(s)
	}
	if len(xm.Args) > maxArgs {
		return nil, errors.New("too many arguments")
	}
	names := map[string]bool{}
	for _, xa := range xm.Args {
		if !identRE.MatchString(xa.Name) || names[xa.Name] {
			return nil, fmt.Errorf("argument name %q is invalid or repeated", xa.Name)
		}
		names[xa.Name] = true
		if !argTypes[xa.Type] {
			return nil, fmt.Errorf("argument %s: unknown type %q", xa.Name, xa.Type)
		}
		a := &Arg{Name: xa.Name, Type: xa.Type, Interface: xa.Interface, Enum: xa.Enum, AllowNull: xa.AllowNull == "true", Doc: xa.Summary}
		if a.Interface != "" && !identRE.MatchString(a.Interface) {
			return nil, fmt.Errorf("argument %s: bad interface %q", xa.Name, a.Interface)
		}
		if a.Enum != "" && a.Type != "int" && a.Type != "uint" {
			return nil, fmt.Errorf("argument %s: enum on a %s", xa.Name, a.Type)
		}
		m.Args = append(m.Args, a)
	}
	return m, nil
}

func convEnum(xe *xmlEnum) (*Enum, error) {
	if !identRE.MatchString(xe.Name) {
		return nil, fmt.Errorf("name %q is not a lower-case identifier", xe.Name)
	}
	if len(xe.Entries) > maxEnumItems {
		return nil, errors.New("too many entries")
	}
	e := &Enum{Name: xe.Name, Bitfield: xe.Bitfield == "true", Doc: doc(xe.Desc)}
	seen := map[string]bool{}
	for _, xn := range xe.Entries {
		if !entryRE.MatchString(xn.Name) || seen[xn.Name] {
			return nil, fmt.Errorf("entry name %q is invalid or repeated", xn.Name)
		}
		seen[xn.Name] = true
		v, err := strconv.ParseUint(xn.Value, 0, 32)
		if err != nil {
			return nil, fmt.Errorf("entry %s: bad value %q", xn.Name, xn.Value)
		}
		e.Entries = append(e.Entries, &Entry{Name: xn.Name, Value: uint32(v), Doc: xn.Summary})
	}
	return e, nil
}
