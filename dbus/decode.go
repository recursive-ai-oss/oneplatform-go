package dbus

import (
	"encoding/binary"
	"math"
	"reflect"
	"unicode/utf8"
)

// decoder reads marshalled values from buf. Every read is bounds-checked and
// alignment padding must be zero (specification, Marshaling: "alignment
// padding ... must be nul bytes").
type decoder struct {
	buf   []byte
	pos   int
	order binary.ByteOrder
	depth int
}

func (d *decoder) remaining() int { return len(d.buf) - d.pos }

func (d *decoder) pad(n int) error {
	for d.pos%n != 0 {
		if d.pos >= len(d.buf) {
			return malformed("message ends inside alignment padding")
		}
		if d.buf[d.pos] != 0 {
			return malformed("alignment padding at offset %d is not nul", d.pos)
		}
		d.pos++
	}
	return nil
}

func (d *decoder) take(n int) ([]byte, error) {
	if n < 0 || n > d.remaining() {
		return nil, malformed("need %d bytes at offset %d, %d left", n, d.pos, d.remaining())
	}
	b := d.buf[d.pos : d.pos+n]
	d.pos += n
	return b, nil
}

func (d *decoder) u8() (byte, error) {
	b, err := d.take(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (d *decoder) u16() (uint16, error) {
	if err := d.pad(2); err != nil {
		return 0, err
	}
	b, err := d.take(2)
	if err != nil {
		return 0, err
	}
	return d.order.Uint16(b), nil
}

func (d *decoder) u32() (uint32, error) {
	if err := d.pad(4); err != nil {
		return 0, err
	}
	b, err := d.take(4)
	if err != nil {
		return 0, err
	}
	return d.order.Uint32(b), nil
}

func (d *decoder) u64() (uint64, error) {
	if err := d.pad(8); err != nil {
		return 0, err
	}
	b, err := d.take(8)
	if err != nil {
		return 0, err
	}
	return d.order.Uint64(b), nil
}

func (d *decoder) str() (string, error) {
	n, err := d.u32()
	if err != nil {
		return "", err
	}
	if int64(n)+1 > int64(d.remaining()) {
		return "", malformed("string of %d bytes runs past the end of the message", n)
	}
	b, _ := d.take(int(n) + 1)
	if b[n] != 0 {
		return "", malformed("string is not nul-terminated")
	}
	b = b[:n]
	for _, c := range b {
		if c == 0 {
			return "", malformed("string contains a nul byte")
		}
	}
	if !utf8.Valid(b) {
		return "", malformed("string is not valid UTF-8")
	}
	return string(b), nil
}

func (d *decoder) objectPath() (ObjectPath, error) {
	s, err := d.str()
	if err != nil {
		return "", err
	}
	if !ObjectPath(s).Valid() {
		return "", malformed("%q is not a valid object path", s)
	}
	return ObjectPath(s), nil
}

func (d *decoder) signature() (Signature, error) {
	n, err := d.u8()
	if err != nil {
		return "", err
	}
	b, err := d.take(int(n) + 1)
	if err != nil {
		return "", err
	}
	if b[n] != 0 {
		return "", malformed("signature is not nul-terminated")
	}
	s := Signature(b[:n])
	if err := s.Validate(); err != nil {
		return "", err
	}
	return s, nil
}

func (d *decoder) boolean() (bool, error) {
	v, err := d.u32()
	if err != nil {
		return false, err
	}
	if v > 1 {
		return false, malformed("boolean value %d is not 0 or 1", v)
	}
	return v == 1, nil
}

func (d *decoder) enter() error {
	if d.depth++; d.depth > MaxDepth {
		return malformed("values nest deeper than %d", MaxDepth)
	}
	return nil
}

// arrayEnd reads an array length and the padding to the element alignment and
// returns the offset where the elements end.
func (d *decoder) arrayEnd(elemAlign int) (int, error) {
	n, err := d.u32()
	if err != nil {
		return 0, err
	}
	if n > MaxArrayLength {
		return 0, malformed("array of %d bytes exceeds %d", n, MaxArrayLength)
	}
	if err := d.pad(elemAlign); err != nil {
		return 0, err
	}
	if int64(n) > int64(d.remaining()) {
		return 0, malformed("array of %d bytes runs past the end of the message", n)
	}
	return d.pos + int(n), nil
}

func (d *decoder) variant() (Variant, error) {
	sig, err := d.signature()
	if err != nil {
		return Variant{}, err
	}
	if !sig.IsSingle() {
		return Variant{}, malformed("variant signature %q is not one complete type", sig)
	}
	if err := d.enter(); err != nil {
		return Variant{}, err
	}
	v, err := d.dyn(string(sig))
	d.depth--
	return Variant{Sig: sig, Value: v}, err
}

// dyn decodes the single complete type sig into its dynamic Go form.
func (d *decoder) dyn(sig string) (any, error) {
	switch sig[0] {
	case 'y':
		return d.u8()
	case 'b':
		return d.boolean()
	case 'n':
		v, err := d.u16()
		return int16(v), err
	case 'q':
		return d.u16()
	case 'i':
		v, err := d.u32()
		return int32(v), err
	case 'u':
		return d.u32()
	case 'h':
		v, err := d.u32()
		return UnixFD(v), err
	case 'x':
		v, err := d.u64()
		return int64(v), err
	case 't':
		return d.u64()
	case 'd':
		v, err := d.u64()
		return math.Float64frombits(v), err
	case 's':
		return d.str()
	case 'o':
		return d.objectPath()
	case 'g':
		return d.signature()
	case 'v':
		return d.variant()
	case 'a':
		return d.dynArray(sig)
	case '(':
		if err := d.enter(); err != nil {
			return nil, err
		}
		defer func() { d.depth-- }()
		if err := d.pad(8); err != nil {
			return nil, err
		}
		var out Struct
		for i := 1; i < len(sig)-1; {
			n := skipType(sig, i)
			v, err := d.dyn(sig[i : i+n])
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			i += n
		}
		return out, nil
	}
	return nil, malformed("bad signature %q", sig)
}

func (d *decoder) dynArray(sig string) (any, error) {
	if err := d.enter(); err != nil {
		return nil, err
	}
	defer func() { d.depth-- }()
	elem := sig[1:]
	end, err := d.arrayEnd(alignOf(elem[0]))
	if err != nil {
		return nil, err
	}
	if elem == "y" {
		b, _ := d.take(end - d.pos)
		return append([]byte{}, b...), nil
	}
	if elem[0] == '{' {
		ksig, vsig := elem[1:2], elem[2:len(elem)-1]
		out := []DictEntry{}
		for d.pos < end {
			if err := d.pad(8); err != nil {
				return nil, err
			}
			k, err := d.dyn(ksig)
			if err != nil {
				return nil, err
			}
			v, err := d.dyn(vsig)
			if err != nil {
				return nil, err
			}
			out = append(out, DictEntry{Key: k, Value: v})
			if d.pos > end {
				return nil, malformed("array element runs past the end of the array")
			}
		}
		return out, nil
	}
	out := []any{}
	for d.pos < end {
		v, err := d.dyn(elem)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		if d.pos > end {
			return nil, malformed("array element runs past the end of the array")
		}
	}
	return out, nil
}

// into decodes the single complete type sig into dst, which must be settable.
func (d *decoder) into(sig string, dst reflect.Value) error {
	if dst.Kind() == reflect.Pointer {
		if dst.IsNil() {
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		return d.into(sig, dst.Elem())
	}
	if dst.Kind() == reflect.Interface && dst.NumMethod() == 0 {
		v, err := d.dyn(sig)
		if err != nil {
			return err
		}
		dst.Set(reflect.ValueOf(v))
		return nil
	}
	bad := func() error { return invalid("D-Bus %q cannot be stored in a %s", sig, dst.Type()) }
	k := dst.Kind()
	switch sig[0] {
	case 'y':
		if k != reflect.Uint8 {
			return bad()
		}
		v, err := d.u8()
		dst.SetUint(uint64(v))
		return err
	case 'b':
		if k != reflect.Bool {
			return bad()
		}
		v, err := d.boolean()
		dst.SetBool(v)
		return err
	case 'n':
		if k != reflect.Int16 {
			return bad()
		}
		v, err := d.u16()
		dst.SetInt(int64(int16(v)))
		return err
	case 'q':
		if k != reflect.Uint16 {
			return bad()
		}
		v, err := d.u16()
		dst.SetUint(uint64(v))
		return err
	case 'i':
		if k != reflect.Int32 {
			return bad()
		}
		v, err := d.u32()
		dst.SetInt(int64(int32(v)))
		return err
	case 'u', 'h':
		if k != reflect.Uint32 {
			return bad()
		}
		v, err := d.u32()
		dst.SetUint(uint64(v))
		return err
	case 'x':
		if k != reflect.Int64 {
			return bad()
		}
		v, err := d.u64()
		dst.SetInt(int64(v))
		return err
	case 't':
		if k != reflect.Uint64 {
			return bad()
		}
		v, err := d.u64()
		dst.SetUint(v)
		return err
	case 'd':
		if k != reflect.Float64 {
			return bad()
		}
		v, err := d.u64()
		dst.SetFloat(math.Float64frombits(v))
		return err
	case 's', 'o', 'g':
		if k != reflect.String {
			return bad()
		}
		var s string
		var err error
		switch sig[0] {
		case 's':
			s, err = d.str()
		case 'o':
			var p ObjectPath
			p, err = d.objectPath()
			s = string(p)
		default:
			var g Signature
			g, err = d.signature()
			s = string(g)
		}
		dst.SetString(s)
		return err
	case 'v':
		if dst.Type() != variantType {
			return bad()
		}
		v, err := d.variant()
		dst.Set(reflect.ValueOf(v))
		return err
	case 'a':
		return d.intoArray(sig, dst)
	case '(':
		return d.intoStruct(sig, dst)
	}
	return malformed("bad signature %q", sig)
}

func (d *decoder) intoArray(sig string, dst reflect.Value) error {
	if err := d.enter(); err != nil {
		return err
	}
	defer func() { d.depth-- }()
	elem := sig[1:]
	bad := func() error { return invalid("D-Bus %q cannot be stored in a %s", sig, dst.Type()) }
	t := dst.Type()
	switch {
	case elem[0] == '{' && dst.Kind() == reflect.Map:
	case elem[0] == '{' && dst.Kind() == reflect.Slice && t.Elem() == dictEntryTyp:
	case dst.Kind() == reflect.Slice && elem[0] != '{':
	default:
		return bad()
	}
	end, err := d.arrayEnd(alignOf(elem[0]))
	if err != nil {
		return err
	}
	if elem == "y" && t.Elem().Kind() == reflect.Uint8 {
		b, _ := d.take(end - d.pos)
		dst.SetBytes(append([]byte{}, b...))
		return nil
	}
	if dst.Kind() == reflect.Map {
		ksig, vsig := elem[1:2], elem[2:len(elem)-1]
		m := reflect.MakeMap(t)
		for d.pos < end {
			if err := d.pad(8); err != nil {
				return err
			}
			k := reflect.New(t.Key()).Elem()
			if err := d.into(ksig, k); err != nil {
				return err
			}
			v := reflect.New(t.Elem()).Elem()
			if err := d.into(vsig, v); err != nil {
				return err
			}
			m.SetMapIndex(k, v)
			if d.pos > end {
				return malformed("array element runs past the end of the array")
			}
		}
		dst.Set(m)
		return nil
	}
	s := reflect.MakeSlice(t, 0, 0)
	for d.pos < end {
		var e reflect.Value
		if elem[0] == '{' {
			ksig, vsig := elem[1:2], elem[2:len(elem)-1]
			if err := d.pad(8); err != nil {
				return err
			}
			k, err := d.dyn(ksig)
			if err != nil {
				return err
			}
			v, err := d.dyn(vsig)
			if err != nil {
				return err
			}
			e = reflect.ValueOf(DictEntry{Key: k, Value: v})
		} else {
			e = reflect.New(t.Elem()).Elem()
			if err := d.into(elem, e); err != nil {
				return err
			}
		}
		s = reflect.Append(s, e)
		if d.pos > end {
			return malformed("array element runs past the end of the array")
		}
	}
	dst.Set(s)
	return nil
}

func (d *decoder) intoStruct(sig string, dst reflect.Value) error {
	if err := d.enter(); err != nil {
		return err
	}
	defer func() { d.depth-- }()
	var fsigs []string
	for i := 1; i < len(sig)-1; {
		n := skipType(sig, i)
		fsigs = append(fsigs, sig[i:i+n])
		i += n
	}
	switch {
	case dst.Kind() == reflect.Struct:
		idx := structFields(dst.Type())
		if len(idx) != len(fsigs) {
			return invalid("%s has %d fields, D-Bus %q has %d", dst.Type(), len(idx), sig, len(fsigs))
		}
		if err := d.pad(8); err != nil {
			return err
		}
		for n, f := range fsigs {
			if err := d.into(f, dst.Field(idx[n])); err != nil {
				return err
			}
		}
		return nil
	case dst.Kind() == reflect.Slice && dst.Type().Elem().Kind() == reflect.Interface && dst.Type().Elem().NumMethod() == 0:
		if err := d.pad(8); err != nil {
			return err
		}
		s := reflect.MakeSlice(dst.Type(), len(fsigs), len(fsigs))
		for n, f := range fsigs {
			if err := d.into(f, s.Index(n)); err != nil {
				return err
			}
		}
		dst.Set(s)
		return nil
	}
	return invalid("D-Bus %q cannot be stored in a %s", sig, dst.Type())
}

// Decode unmarshals a message body with signature sig from data in the given
// byte order into the values vals point to. Each destination is a non-nil
// pointer whose Go type must match the D-Bus type (see the package
// documentation); a destination of type any receives the dynamic form.
// Trailing bytes are an error wrapping [ErrMalformed].
func Decode(order binary.ByteOrder, sig Signature, data []byte, vals ...any) error {
	types, err := sig.Split()
	if err != nil {
		return err
	}
	if len(types) != len(vals) {
		return invalid("signature %q describes %d values, got %d destinations", sig, len(types), len(vals))
	}
	d := &decoder{buf: data, order: orderOf(order)}
	for i, t := range types {
		rv := reflect.ValueOf(vals[i])
		if rv.Kind() != reflect.Pointer || rv.IsNil() {
			return invalid("destination %d is not a non-nil pointer", i)
		}
		if err := d.into(string(t), rv.Elem()); err != nil {
			return err
		}
	}
	if d.pos != len(data) {
		return malformed("%d trailing bytes after the body", len(data)-d.pos)
	}
	return nil
}

// DecodeDynamic unmarshals a message body with signature sig from data into
// the dynamic Go form of each value.
func DecodeDynamic(order binary.ByteOrder, sig Signature, data []byte) ([]any, error) {
	types, err := sig.Split()
	if err != nil {
		return nil, err
	}
	d := &decoder{buf: data, order: orderOf(order)}
	out := make([]any, 0, len(types))
	for _, t := range types {
		v, err := d.dyn(string(t))
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if d.pos != len(data) {
		return nil, malformed("%d trailing bytes after the body", len(data)-d.pos)
	}
	return out, nil
}
