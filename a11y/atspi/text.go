package atspi

import (
	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
)

// textIface builds org.a11y.atspi.Text over a node's Text. Offsets are
// characters (Unicode code points), as the interface specifies.
func (b *Bridge) textIface(id a11y.NodeID) dbus.Interface {
	load := func() ([]rune, a11y.Node, error) {
		n, ok := b.prov.Node(id)
		if !ok {
			return nil, n, errGone(id)
		}
		return []rune(n.Text), n, nil
	}
	// str answers the (sii) of the string-at-offset family: the unit around,
	// before or after an offset.
	str := func(shift int, legacy bool) func(*dbus.Message) ([]any, error) {
		return func(c *dbus.Message) ([]any, error) {
			var off int32
			var g uint32
			if err := c.Store(&off, &g); err != nil {
				return nil, badArg("%s: %v", c.Member, err)
			}
			if legacy {
				var ok bool
				if g, ok = boundaryGranularity(g); !ok {
					return nil, badArg("%s: unknown boundary type", c.Member)
				}
			}
			t, _, err := load()
			if err != nil {
				return nil, err
			}
			s, e, ok := textUnit(t, int(off), g)
			if ok && shift < 0 {
				if s == 0 {
					s, e = 0, 0
				} else {
					s, e, ok = textUnit(t, s-1, g)
				}
			} else if ok && shift > 0 {
				if e >= len(t) {
					s, e = len(t), len(t)
				} else {
					s, e, ok = textUnit(t, e, g)
				}
			}
			if !ok {
				return nil, badArg("%s: offset %d out of range or unknown granularity", c.Member, off)
			}
			return []any{dbus.Struct{string(t[s:e]), int32(s), int32(e)}}, nil
		}
	}
	strSig := []dbus.Arg{arg("", "(sii)")}
	selection := func(n *a11y.Node, l int) (int, int, bool) {
		s, e := n.SelectionStart, n.SelectionEnd
		if s == e {
			return 0, 0, false
		}
		if s > e {
			s, e = e, s
		}
		s, e = clampRange(s, e, l)
		return s, e, s != e
	}
	setSel := func(s, e int) bool {
		return b.prov.Perform(id, a11y.ActionSetSelection, a11y.ActionArgs{Start: s, End: e})
	}
	extents := func(coord uint32) (dbus.Struct, error) {
		n, ok := b.prov.Node(id)
		if !ok {
			return nil, errGone(id)
		}
		dx, dy := b.windowOrigin(coord)
		e := rect32(n.Bounds, dx, dy)
		return dbus.Struct{e[0], e[1], e[2], e[3]}, nil
	}
	return dbus.Interface{
		Name: ifText,
		Properties: []dbus.Property{
			{Name: "CharacterCount", Signature: "i", Get: func() (any, error) {
				t, _, err := load()
				return int32(len(t)), err
			}},
			{Name: "CaretOffset", Signature: "i", Get: func() (any, error) {
				t, n, err := load()
				_, e := clampRange(0, n.SelectionEnd, len(t))
				return int32(e), err
			}},
		},
		Methods: []dbus.Method{
			{Name: "GetText", In: []dbus.Arg{arg("start", "i"), arg("end", "i")}, Out: []dbus.Arg{arg("", "s")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var s, e int32
					if err := c.Store(&s, &e); err != nil {
						return nil, badArg("GetText: %v", err)
					}
					t, _, err := load()
					if err != nil {
						return nil, err
					}
					si, ei := clampRange(int(s), int(e), len(t))
					return []any{string(t[si:ei])}, nil
				}},
			{Name: "GetCaretOffset", Out: []dbus.Arg{arg("", "i")}, Handler: func(*dbus.Message) ([]any, error) {
				t, n, err := load()
				_, e := clampRange(0, n.SelectionEnd, len(t))
				return []any{int32(e)}, err
			}},
			{Name: "SetCaretOffset", In: []dbus.Arg{arg("offset", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var o int32
					if err := c.Store(&o); err != nil {
						return nil, badArg("SetCaretOffset: %v", err)
					}
					t, _, err := load()
					if err != nil {
						return nil, err
					}
					if o < 0 || int(o) > len(t) {
						return []any{false}, nil
					}
					return []any{setSel(int(o), int(o))}, nil
				}},
			{Name: "GetCharacterAtOffset", In: []dbus.Arg{arg("offset", "i")}, Out: []dbus.Arg{arg("", "i")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var o int32
					if err := c.Store(&o); err != nil {
						return nil, badArg("GetCharacterAtOffset: %v", err)
					}
					t, _, err := load()
					if err != nil {
						return nil, err
					}
					if o < 0 || int(o) >= len(t) {
						return nil, badArg("offset %d out of range 0..%d", o, len(t))
					}
					return []any{int32(t[o])}, nil
				}},
			{Name: "GetStringAtOffset", In: []dbus.Arg{arg("offset", "i"), arg("granularity", "u")}, Out: strSig, Handler: str(0, false)},
			{Name: "GetTextAtOffset", In: []dbus.Arg{arg("offset", "i"), arg("type", "u")}, Out: strSig, Handler: str(0, true)},
			{Name: "GetTextBeforeOffset", In: []dbus.Arg{arg("offset", "i"), arg("type", "u")}, Out: strSig, Handler: str(-1, true)},
			{Name: "GetTextAfterOffset", In: []dbus.Arg{arg("offset", "i"), arg("type", "u")}, Out: strSig, Handler: str(1, true)},
			{Name: "GetNSelections", Out: []dbus.Arg{arg("", "i")}, Handler: func(*dbus.Message) ([]any, error) {
				t, n, err := load()
				if _, _, ok := selection(&n, len(t)); ok {
					return []any{int32(1)}, err
				}
				return []any{int32(0)}, err
			}},
			{Name: "GetSelection", In: []dbus.Arg{arg("n", "i")}, Out: []dbus.Arg{arg("start", "i"), arg("end", "i")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var i int32
					if err := c.Store(&i); err != nil {
						return nil, badArg("GetSelection: %v", err)
					}
					t, n, err := load()
					if err != nil {
						return nil, err
					}
					s, e, ok := selection(&n, len(t))
					if i != 0 || !ok {
						return nil, badArg("no selection %d", i)
					}
					return []any{int32(s), int32(e)}, nil
				}},
			{Name: "AddSelection", In: []dbus.Arg{arg("start", "i"), arg("end", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var s, e int32
					if err := c.Store(&s, &e); err != nil {
						return nil, badArg("AddSelection: %v", err)
					}
					return []any{setSel(int(s), int(e))}, nil
				}},
			{Name: "SetSelection", In: []dbus.Arg{arg("n", "i"), arg("start", "i"), arg("end", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var i, s, e int32
					if err := c.Store(&i, &s, &e); err != nil {
						return nil, badArg("SetSelection: %v", err)
					}
					t, _, err := load()
					if err != nil {
						return nil, err
					}
					if i != 0 || s < 0 || e < 0 || int(s) > len(t) || int(e) > len(t) {
						return []any{false}, nil
					}
					return []any{setSel(int(s), int(e))}, nil
				}},
			{Name: "RemoveSelection", In: []dbus.Arg{arg("n", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var i int32
					if err := c.Store(&i); err != nil {
						return nil, badArg("RemoveSelection: %v", err)
					}
					_, n, err := load()
					if err != nil || i != 0 {
						return []any{false}, err
					}
					return []any{setSel(n.SelectionEnd, n.SelectionEnd)}, nil
				}},
			{Name: "GetCharacterExtents", In: []dbus.Arg{arg("offset", "i"), arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "(iiii)")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var o int32
					var t uint32
					if err := c.Store(&o, &t); err != nil {
						return nil, badArg("GetCharacterExtents: %v", err)
					}
					e, err := extents(t)
					return []any{e}, err
				}},
			{Name: "GetRangeExtents", In: []dbus.Arg{arg("start", "i"), arg("end", "i"), arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "(iiii)")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var s, en int32
					var t uint32
					if err := c.Store(&s, &en, &t); err != nil {
						return nil, badArg("GetRangeExtents: %v", err)
					}
					e, err := extents(t)
					return []any{e}, err
				}},
			{Name: "GetOffsetAtPoint", In: []dbus.Arg{arg("x", "i"), arg("y", "i"), arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "i")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var x, y int32
					var t uint32
					if err := c.Store(&x, &y, &t); err != nil {
						return nil, badArg("GetOffsetAtPoint: %v", err)
					}
					return []any{int32(-1)}, nil // the model has no glyph geometry
				}},
			{Name: "GetAttributes", In: []dbus.Arg{arg("offset", "i")}, Out: []dbus.Arg{arg("", "(a{ss}ii)")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var o int32
					if err := c.Store(&o); err != nil {
						return nil, badArg("GetAttributes: %v", err)
					}
					t, _, err := load()
					return []any{dbus.Struct{map[string]string{}, int32(0), int32(len(t))}}, err
				}},
			{Name: "GetAttributeRun", In: []dbus.Arg{arg("offset", "i"), arg("include_defaults", "b")}, Out: []dbus.Arg{arg("", "(a{ss}ii)")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var o int32
					var d bool
					if err := c.Store(&o, &d); err != nil {
						return nil, badArg("GetAttributeRun: %v", err)
					}
					t, _, err := load()
					return []any{dbus.Struct{map[string]string{}, int32(0), int32(len(t))}}, err
				}},
			{Name: "GetDefaultAttributes", Out: []dbus.Arg{arg("", "a{ss}")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{map[string]string{}}, nil
			}},
			{Name: "GetAttributeValue", In: []dbus.Arg{arg("offset", "i"), arg("name", "s")}, Out: []dbus.Arg{arg("", "s")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var o int32
					var name string
					if err := c.Store(&o, &name); err != nil {
						return nil, badArg("GetAttributeValue: %v", err)
					}
					return []any{""}, nil
				}},
		},
	}
}

// editableIface builds org.a11y.atspi.EditableText: replacing a text field's
// content goes to the application as SetValue with the new text.
func (b *Bridge) editableIface(id a11y.NodeID) dbus.Interface {
	edit := func(f func(t []rune) ([]rune, bool)) (bool, error) {
		n, ok := b.prov.Node(id)
		if !ok {
			return false, errGone(id)
		}
		if !isEditable(&n) {
			return false, nil
		}
		t, ok := f([]rune(n.Text))
		if !ok {
			return false, nil
		}
		return b.prov.Perform(id, a11y.ActionSetValue, a11y.ActionArgs{Text: string(t)}), nil
	}
	return dbus.Interface{
		Name: ifEditable,
		Methods: []dbus.Method{
			{Name: "SetTextContents", In: []dbus.Arg{arg("text", "s")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var s string
					if err := c.Store(&s); err != nil {
						return nil, badArg("SetTextContents: %v", err)
					}
					ok, err := edit(func([]rune) ([]rune, bool) { return []rune(s), true })
					return []any{ok}, err
				}},
			{Name: "InsertText", In: []dbus.Arg{arg("position", "i"), arg("text", "s"), arg("length", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var p, l int32
					var s string
					if err := c.Store(&p, &s, &l); err != nil {
						return nil, badArg("InsertText: %v", err)
					}
					ins := []rune(s)
					if l >= 0 && int(l) < len(ins) {
						ins = ins[:l]
					}
					ok, err := edit(func(t []rune) ([]rune, bool) {
						if p < 0 || int(p) > len(t) {
							return nil, false
						}
						out := append(append(append([]rune{}, t[:p]...), ins...), t[p:]...)
						return out, true
					})
					return []any{ok}, err
				}},
			{Name: "DeleteText", In: []dbus.Arg{arg("start", "i"), arg("end", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var s, e int32
					if err := c.Store(&s, &e); err != nil {
						return nil, badArg("DeleteText: %v", err)
					}
					ok, err := edit(func(t []rune) ([]rune, bool) {
						if s < 0 || e < s || int(e) > len(t) {
							return nil, false
						}
						return append(append([]rune{}, t[:s]...), t[e:]...), true
					})
					return []any{ok}, err
				}},
			{Name: "CopyText", In: []dbus.Arg{arg("start", "i"), arg("end", "i")},
				Handler: func(*dbus.Message) ([]any, error) { return nil, nil }},
			{Name: "CutText", In: []dbus.Arg{arg("start", "i"), arg("end", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(*dbus.Message) ([]any, error) { return []any{false}, nil }},
			{Name: "PasteText", In: []dbus.Arg{arg("position", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(*dbus.Message) ([]any, error) { return []any{false}, nil }},
		},
	}
}
