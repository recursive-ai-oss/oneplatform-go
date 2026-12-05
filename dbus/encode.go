package dbus

import (
	"cmp"
	"encoding/binary"
	"math"
	"reflect"
	"slices"
	"unicode/utf8"
)

type encoder struct {
	buf   []byte
	order byteOrder
	depth int
}

// byteOrder is the part of encoding/binary the codec needs; only the two
// standard orders implement it.
type byteOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

func orderOf(o binary.ByteOrder) byteOrder {
	if o == binary.ByteOrder(binary.BigEndian) {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

func (e *encoder) pad(n int) {
	for len(e.buf)%n != 0 {
		e.buf = append(e.buf, 0)
	}
}

func (e *encoder) u32(v uint32) {
	e.pad(4)
	e.buf = e.order.AppendUint32(e.buf, v)
}

func (e *encoder) str(s string) {
	e.u32(uint32(len(s)))
	e.buf = append(e.buf, s...)
	e.buf = append(e.buf, 0)
}

func (e *encoder) sig(s string) {
	e.buf = append(e.buf, byte(len(s)))
	e.buf = append(e.buf, s...)
	e.buf = append(e.buf, 0)
}

func checkString(s string) error {
	if !utf8.ValidString(s) {
		return invalid("string is not valid UTF-8")
	}
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return invalid("string contains a NUL byte")
		}
	}
	return nil
}

func unwrap(v reflect.Value) (reflect.Value, error) {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return v, invalid("nil value")
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return v, invalid("nil value")
	}
	return v, nil
}

// value encodes v as the single complete type sig.
func (e *encoder) value(sig string, v reflect.Value) error {
	var err error
	if v, err = unwrap(v); err != nil {
		return err
	}
	c := sig[0]
	bad := func() error { return invalid("a %s cannot be encoded as %q", v.Type(), sig) }
	switch c {
	case 'y':
		if v.Kind() != reflect.Uint8 {
			return bad()
		}
		e.buf = append(e.buf, byte(v.Uint()))
	case 'b':
		if v.Kind() != reflect.Bool {
			return bad()
		}
		var x uint32
		if v.Bool() {
			x = 1
		}
		e.u32(x)
	case 'n':
		if v.Kind() != reflect.Int16 {
			return bad()
		}
		e.pad(2)
		e.buf = e.order.AppendUint16(e.buf, uint16(v.Int()))
	case 'q':
		if v.Kind() != reflect.Uint16 {
			return bad()
		}
		e.pad(2)
		e.buf = e.order.AppendUint16(e.buf, uint16(v.Uint()))
	case 'i':
		if v.Kind() != reflect.Int32 {
			return bad()
		}
		e.u32(uint32(v.Int()))
	case 'u', 'h':
		if v.Kind() != reflect.Uint32 {
			return bad()
		}
		e.u32(uint32(v.Uint()))
	case 'x':
		if v.Kind() != reflect.Int64 {
			return bad()
		}
		e.pad(8)
		e.buf = e.order.AppendUint64(e.buf, uint64(v.Int()))
	case 't':
		if v.Kind() != reflect.Uint64 {
			return bad()
		}
		e.pad(8)
		e.buf = e.order.AppendUint64(e.buf, v.Uint())
	case 'd':
		if v.Kind() != reflect.Float64 {
			return bad()
		}
		e.pad(8)
		e.buf = e.order.AppendUint64(e.buf, math.Float64bits(v.Float()))
	case 's', 'o', 'g':
		if v.Kind() != reflect.String {
			return bad()
		}
		s := v.String()
		if err := checkString(s); err != nil {
			return err
		}
		switch c {
		case 'o':
			if !ObjectPath(s).Valid() {
				return invalid("%q is not a valid object path", s)
			}
		case 'g':
			if err := Signature(s).Validate(); err != nil {
				return invalid("%q is not a valid signature", s)
			}
		}
		if c == 'g' {
			e.sig(s)
		} else {
			e.str(s)
		}
	case 'v':
		var vr Variant
		if v.Type() == variantType {
			vr = v.Interface().(Variant)
		} else if vr, err = MakeVariant(v.Interface()); err != nil {
			return err
		}
		if vr.Sig == "" {
			if vr, err = MakeVariant(vr.Value); err != nil {
				return err
			}
		}
		if !vr.Sig.IsSingle() {
			return invalid("variant signature %q is not one complete type", vr.Sig)
		}
		if e.depth++; e.depth > MaxDepth {
			return invalid("values nest deeper than %d", MaxDepth)
		}
		e.sig(string(vr.Sig))
		err = e.value(string(vr.Sig), reflect.ValueOf(vr.Value))
		e.depth--
		return err
	case 'a':
		return e.array(sig, v)
	case '(':
		return e.structure(sig, v)
	default:
		return invalid("bad signature %q", sig)
	}
	return nil
}

func (e *encoder) array(sig string, v reflect.Value) error {
	if e.depth++; e.depth > MaxDepth {
		return invalid("values nest deeper than %d", MaxDepth)
	}
	defer func() { e.depth-- }()
	elem := sig[1:]
	e.u32(0)
	lenAt := len(e.buf) - 4
	e.pad(alignOf(elem[0]))
	start := len(e.buf)
	switch {
	case elem[0] == '{':
		if err := e.dict(elem, v); err != nil {
			return err
		}
	case v.Kind() == reflect.Slice || v.Kind() == reflect.Array:
		if elem == "y" && v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			e.buf = append(e.buf, v.Bytes()...)
			break
		}
		for i := 0; i < v.Len(); i++ {
			if err := e.value(elem, v.Index(i)); err != nil {
				return err
			}
			if len(e.buf)-start > MaxArrayLength {
				return invalid("array exceeds %d bytes", MaxArrayLength)
			}
		}
	default:
		return invalid("a %s cannot be encoded as %q", v.Type(), sig)
	}
	n := len(e.buf) - start
	if n > MaxArrayLength {
		return invalid("array of %d bytes exceeds %d", n, MaxArrayLength)
	}
	e.order.PutUint32(e.buf[lenAt:], uint32(n))
	return nil
}

// dict encodes the entries of a{kv}; elem is "{kv}".
func (e *encoder) dict(elem string, v reflect.Value) error {
	ksig := elem[1:2]
	vsig := elem[2 : len(elem)-1]
	entry := func(k, val reflect.Value) error {
		e.pad(8)
		if err := e.value(ksig, k); err != nil {
			return err
		}
		return e.value(vsig, val)
	}
	switch v.Kind() {
	case reflect.Map:
		keys := v.MapKeys()
		slices.SortFunc(keys, compareKeys)
		for _, k := range keys {
			if err := entry(k, v.MapIndex(k)); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			d, err := unwrap(v.Index(i))
			if err != nil {
				return err
			}
			if d.Type() != dictEntryTyp {
				return invalid("a %s cannot be a dictionary entry (use DictEntry)", d.Type())
			}
			if err := entry(d.Field(0), d.Field(1)); err != nil {
				return err
			}
		}
	default:
		return invalid("a %s cannot be encoded as a dictionary", v.Type())
	}
	return nil
}

func compareKeys(a, b reflect.Value) int {
	a, b = reflect.Indirect(a), reflect.Indirect(b)
	if a.Kind() == reflect.Interface {
		a, b = a.Elem(), b.Elem()
	}
	switch a.Kind() {
	case reflect.String:
		return cmp.Compare(a.String(), b.String())
	case reflect.Int16, reflect.Int32, reflect.Int64:
		return cmp.Compare(a.Int(), b.Int())
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return cmp.Compare(a.Uint(), b.Uint())
	case reflect.Float64:
		return cmp.Compare(a.Float(), b.Float())
	case reflect.Bool:
		if a.Bool() == b.Bool() {
			return 0
		}
		if !a.Bool() {
			return -1
		}
		return 1
	}
	return 0
}

func (e *encoder) structure(sig string, v reflect.Value) error {
	if e.depth++; e.depth > MaxDepth {
		return invalid("values nest deeper than %d", MaxDepth)
	}
	defer func() { e.depth-- }()
	// Field signatures, from "(...)".
	var fsigs []string
	for i := 1; i < len(sig)-1; {
		n := skipType(sig, i)
		fsigs = append(fsigs, sig[i:i+n])
		i += n
	}
	var fields []reflect.Value
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fields = append(fields, v.Index(i))
		}
	case reflect.Struct:
		for _, i := range structFields(v.Type()) {
			fields = append(fields, v.Field(i))
		}
	default:
		return invalid("a %s cannot be encoded as %q", v.Type(), sig)
	}
	if len(fields) != len(fsigs) {
		return invalid("%s has %d fields, signature %q needs %d", v.Type(), len(fields), sig, len(fsigs))
	}
	e.pad(8)
	for i, f := range fsigs {
		if err := e.value(f, fields[i]); err != nil {
			return err
		}
	}
	return nil
}

// Encode marshals vals as a message body with signature sig in the given byte
// order. When sig is empty it is inferred from the Go types of vals
// ([SignatureOf]). The result is aligned as at the start of a message body.
func Encode(order binary.ByteOrder, sig Signature, vals ...any) ([]byte, Signature, error) {
	var err error
	if sig == "" && len(vals) > 0 {
		if sig, err = SignatureOf(vals...); err != nil {
			return nil, "", err
		}
	}
	types, err := sig.Split()
	if err != nil {
		return nil, "", err
	}
	if len(types) != len(vals) {
		return nil, "", invalid("signature %q describes %d values, got %d", sig, len(types), len(vals))
	}
	e := &encoder{order: orderOf(order)}
	for i, t := range types {
		if err := e.value(string(t), reflect.ValueOf(vals[i])); err != nil {
			return nil, "", err
		}
	}
	return e.buf, sig, nil
}
