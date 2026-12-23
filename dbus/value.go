package dbus

import (
	"fmt"
	"reflect"
)

// Variant is a D-Bus variant: a value together with its signature. Sig must be
// one complete type. When it is empty, encoding infers it from the Go type of
// Value.
type Variant struct {
	// Sig is the type of Value, one complete type.
	Sig   Signature
	Value any
}

// MakeVariant returns a Variant holding v with the signature its Go type
// implies (see the package documentation). It fails for values that need an
// explicit signature, such as []any or int.
func MakeVariant(v any) (Variant, error) {
	if vv, ok := v.(Variant); ok {
		return vv, nil
	}
	sig, err := SignatureOf(v)
	if err != nil {
		return Variant{}, err
	}
	return Variant{Sig: sig, Value: v}, nil
}

// UnixFD is a unix file descriptor value: on the wire an index into the
// message's file descriptor array, see [Message.Files] and [Message.AddFile].
type UnixFD uint32

// DictEntry is one entry of an a{kv} array when the dictionary must keep wire
// order or duplicate keys, which a Go map cannot. Decoding into any produces
// []DictEntry; encoding accepts it wherever a map is accepted.
type DictEntry struct {
	// Key is of a basic type; Value is of any type.
	Key   any
	Value any
}

// Struct is a D-Bus structure with an explicit field list, for encoding and
// dynamic decoding without a Go struct type.
type Struct []any

var (
	variantType   = reflect.TypeFor[Variant]()
	objectPathTyp = reflect.TypeFor[ObjectPath]()
	signatureTyp  = reflect.TypeFor[Signature]()
	unixFDTyp     = reflect.TypeFor[UnixFD]()
	dictEntryTyp  = reflect.TypeFor[DictEntry]()
	structTyp     = reflect.TypeFor[Struct]()
)

// SignatureOf returns the signature the Go types of vals imply, concatenated.
// Types that cannot be inferred (any, []any, int, uint, DictEntry slices,
// pointers to them) are an error wrapping [ErrInvalid]: encode those with an
// explicit signature.
func SignatureOf(vals ...any) (Signature, error) {
	var b []byte
	for _, v := range vals {
		if v == nil {
			return "", invalid("cannot infer a signature for nil")
		}
		var err error
		b, err = appendSig(b, reflect.TypeOf(v), 0)
		if err != nil {
			return "", err
		}
	}
	s := Signature(b)
	if len(s) > MaxSignatureLength {
		return "", invalid("signature of %d bytes exceeds %d", len(s), MaxSignatureLength)
	}
	return s, nil
}

func appendSig(b []byte, t reflect.Type, depth int) ([]byte, error) {
	if depth > MaxNesting {
		return nil, invalid("type %s nests deeper than %d", t, MaxNesting)
	}
	switch t {
	case variantType:
		return append(b, 'v'), nil
	case objectPathTyp:
		return append(b, 'o'), nil
	case signatureTyp:
		return append(b, 'g'), nil
	case unixFDTyp:
		return append(b, 'h'), nil
	case dictEntryTyp, structTyp:
		return nil, invalid("type %s needs an explicit signature", t)
	}
	switch t.Kind() {
	case reflect.Uint8:
		return append(b, 'y'), nil
	case reflect.Bool:
		return append(b, 'b'), nil
	case reflect.Int16:
		return append(b, 'n'), nil
	case reflect.Uint16:
		return append(b, 'q'), nil
	case reflect.Int32:
		return append(b, 'i'), nil
	case reflect.Uint32:
		return append(b, 'u'), nil
	case reflect.Int64:
		return append(b, 'x'), nil
	case reflect.Uint64:
		return append(b, 't'), nil
	case reflect.Float64:
		return append(b, 'd'), nil
	case reflect.String:
		return append(b, 's'), nil
	case reflect.Pointer:
		return appendSig(b, t.Elem(), depth)
	case reflect.Slice, reflect.Array:
		if t.Elem() == dictEntryTyp {
			return nil, invalid("type %s needs an explicit signature", t)
		}
		b = append(b, 'a')
		return appendSig(b, t.Elem(), depth+1)
	case reflect.Map:
		if !isBasicKind(t.Key()) {
			return nil, invalid("map key type %s is not a basic D-Bus type", t.Key())
		}
		b = append(b, 'a', '{')
		var err error
		if b, err = appendSig(b, t.Key(), depth+1); err != nil {
			return nil, err
		}
		if b, err = appendSig(b, t.Elem(), depth+1); err != nil {
			return nil, err
		}
		return append(b, '}'), nil
	case reflect.Struct:
		fields := structFields(t)
		if len(fields) == 0 {
			return nil, invalid("struct type %s has no exported fields", t)
		}
		b = append(b, '(')
		for _, i := range fields {
			var err error
			if b, err = appendSig(b, t.Field(i).Type, depth+1); err != nil {
				return nil, err
			}
		}
		return append(b, ')'), nil
	}
	return nil, invalid("type %s has no D-Bus signature (use a sized integer or an explicit signature)", t)
}

func isBasicKind(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Uint8, reflect.Bool, reflect.Int16, reflect.Uint16, reflect.Int32, reflect.Uint32,
		reflect.Int64, reflect.Uint64, reflect.Float64, reflect.String:
		return true
	}
	return false
}

// structFields lists the indexes of the fields that take part in a structure:
// exported ones not tagged `dbus:"-"`.
func structFields(t reflect.Type) []int {
	var out []int
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || f.Tag.Get("dbus") == "-" {
			continue
		}
		out = append(out, i)
	}
	return out
}

// String formats the variant with its signature.
func (v Variant) String() string { return fmt.Sprintf("@%s %v", v.Sig, v.Value) }
