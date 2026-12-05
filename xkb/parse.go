package xkb

import (
	"fmt"
	"strings"
)

type actionKind uint8

const (
	actNone actionKind = iota
	actSetMods
	actLatchMods
	actLockMods
	actSetGroup
	actLatchGroup
	actLockGroup
	actOther // parsed and validated, no effect on keyboard state here
)

type action struct {
	kind          actionKind
	mods          uint32 // as written (may hold virtual-modifier bits)
	rmods         uint32 // resolved real modifiers
	useModMapMods bool
	clearLocks    bool
	latchToLock   bool
	noLock        bool
	noUnlock      bool
	group         int
	groupAbs      bool
}

func (a *action) affectsState() bool {
	return a != nil && a.kind >= actSetMods && a.kind <= actLockGroup
}

type matchOp uint8

const (
	matchAnyOrNone matchOp = iota
	matchAnyOf
	matchNoneOf
	matchAllOf
	matchExactly
)

type rinterp struct {
	sym      Keysym
	any      bool
	op       matchOp
	mods     uint32
	act      *action
	vmod     int // -1 none
	levelOne bool
	repeat   bool
}

type rtype struct {
	name    string
	mods    uint32
	entries []rentry
	maxLvl  int
}

type rentry struct {
	mods, preserve uint32
	level          int
}

type rkey struct {
	name       string
	groups     [maxGroups]*rgroup
	nGroups    int
	typeAll    string // type = "..." without a group
	hasRepeat  bool
	repeat     bool
	vmodmap    uint32
	clamp      bool
	redirect   int
	hasActions bool
}

type rgroup struct {
	typ     string
	levels  [][]Keysym
	actions []*action
}

type rmodmap struct {
	mods uint32
	keys []string
}

type build struct {
	vmods    map[string]int
	vmodList []string

	seenSect map[string]bool

	minKey, maxKey int64
	haveMin        bool
	haveMax        bool
	names          map[string]uint32
	aliases        map[string]string

	types []*rtype

	interps       []*rinterp
	defInterp     rinterp
	groupNames    [maxGroups]string
	keys          []*rkey
	keyIdx        map[string]*rkey
	vmodDecl      [][2]uint32
	modmaps       []rmodmap
	defaultType   string
	defaultTypeGp [maxGroups]string
}

type abort struct{ err error }

type parser struct {
	lx    *lexer
	tok   token
	depth int
	b     *build
}

func (p *parser) fail(t token, format string, a ...any) {
	panic(abort{&ParseError{Line: t.line, Col: t.col, Msg: fmt.Sprintf(format, a...)}})
}

func (p *parser) advance() token {
	cur := p.tok
	t, err := p.lx.next()
	if err != nil {
		panic(abort{err})
	}
	p.tok = t
	return cur
}

func (p *parser) isP(s string) bool { return p.tok.kind == tPunct && p.tok.text == s }
func (p *parser) isKw(s string) bool {
	return p.tok.kind == tIdent && strings.EqualFold(p.tok.text, s)
}

func (p *parser) expectP(s string) token {
	if !p.isP(s) {
		p.fail(p.tok, "expected %q, found %s", s, describe(p.tok))
	}
	return p.advance()
}

func (p *parser) acceptP(s string) bool {
	if p.isP(s) {
		p.advance()
		return true
	}
	return false
}

func describe(t token) string {
	switch t.kind {
	case tEOF:
		return "end of text"
	case tString:
		return "string"
	case tKeyName:
		return "<" + t.text + ">"
	}
	return "\"" + t.text + "\""
}

func (p *parser) ident() string {
	if p.tok.kind != tIdent {
		p.fail(p.tok, "expected a name, found %s", describe(p.tok))
	}
	return p.advance().text
}

func (p *parser) str() string {
	if p.tok.kind != tString {
		p.fail(p.tok, "expected a string, found %s", describe(p.tok))
	}
	return p.advance().text
}

func (p *parser) integer() int64 {
	neg := false
	if p.isP("-") {
		neg = true
		p.advance()
	} else if p.isP("+") {
		p.advance()
	}
	if p.tok.kind != tInt {
		p.fail(p.tok, "expected a number, found %s", describe(p.tok))
	}
	v := p.advance().num
	if neg {
		v = -v
	}
	return v
}

func (p *parser) open(s string) {
	p.expectP(s)
	p.depth++
	if p.depth > maxDepth {
		p.fail(p.tok, "nesting deeper than %d", maxDepth)
	}
}

func (p *parser) close(s string) {
	p.expectP(s)
	p.depth--
}

// skipBalanced consumes tokens up to (not including) a ',' or the closing
// token at the current depth.
func (p *parser) skipValue(closer string) {
	depth := 0
	for {
		if p.tok.kind == tEOF {
			p.fail(p.tok, "unexpected end of text")
		}
		if p.tok.kind == tPunct {
			switch p.tok.text {
			case "(", "[", "{":
				depth++
				if p.depth+depth > maxDepth {
					p.fail(p.tok, "nesting deeper than %d", maxDepth)
				}
			case ")", "]", "}":
				if depth == 0 {
					return
				}
				depth--
			case ",", ";":
				if depth == 0 {
					return
				}
			}
		}
		p.advance()
	}
}

// ---- top level ----------------------------------------------------------

var sectionFlags = map[string]bool{
	"default": true, "partial": true, "hidden": true, "alphanumeric_keys": true, "modifier_keys": true,
	"keypad_keys": true, "function_keys": true, "alternate_group": true,
}

func parseText(src string) (b *build, err error) {
	if len(src) > maxInput {
		return nil, &ParseError{Msg: "keymap text larger than the 4 MiB limit"}
	}
	b = &build{
		vmods:    map[string]int{},
		seenSect: map[string]bool{},
		names:    map[string]uint32{},
		aliases:  map[string]string{},
		keyIdx:   map[string]*rkey{},
	}
	b.defInterp = rinterp{vmod: -1}
	p := &parser{lx: newLexer(src), b: b}
	defer func() {
		if r := recover(); r != nil {
			a, ok := r.(abort)
			if !ok {
				panic(r)
			}
			b, err = nil, a.err
		}
	}()
	p.advance()
	for p.tok.kind == tIdent && sectionFlags[strings.ToLower(p.tok.text)] {
		p.advance()
	}
	if !p.isKw("xkb_keymap") {
		p.fail(p.tok, "expected xkb_keymap, found %s", describe(p.tok))
	}
	p.advance()
	if p.tok.kind == tString {
		p.advance()
	}
	p.open("{")
	for !p.isP("}") {
		for p.tok.kind == tIdent && sectionFlags[strings.ToLower(p.tok.text)] {
			p.advance()
		}
		if p.tok.kind != tIdent {
			p.fail(p.tok, "expected a section, found %s", describe(p.tok))
		}
		name := strings.ToLower(p.tok.text)
		if name == "xkb_compatibility" || name == "xkb_compat_map" {
			name = "xkb_compat" // spellings xkbcomp writes
		}
		switch name {
		case "xkb_keycodes", "xkb_types", "xkb_compat", "xkb_symbols", "xkb_geometry":
		default:
			p.fail(p.tok, "unknown section %q", p.tok.text)
		}
		at := p.advance()
		if b.seenSect[name] {
			p.fail(at, "section %s given twice", name)
		}
		b.seenSect[name] = true
		if p.tok.kind == tString {
			p.advance()
		}
		p.open("{")
		switch name {
		case "xkb_keycodes":
			p.keycodes()
		case "xkb_types":
			p.types()
		case "xkb_compat":
			p.compat()
		case "xkb_symbols":
			p.symbols()
		default: // geometry carries nothing a keyboard state needs
			p.skipSection()
		}
		p.close("}")
		p.expectP(";")
	}
	p.close("}")
	p.acceptP(";")
	if p.tok.kind != tEOF {
		p.fail(p.tok, "unexpected %s after the keymap", describe(p.tok))
	}
	if !b.seenSect["xkb_keycodes"] || !b.seenSect["xkb_symbols"] {
		return nil, &ParseError{Msg: "keymap needs xkb_keycodes and xkb_symbols sections"}
	}
	return b, nil
}

func (p *parser) skipSection() {
	for !p.isP("}") {
		if p.tok.kind == tEOF {
			p.fail(p.tok, "unexpected end of text")
		}
		if p.isP("{") || p.isP("(") || p.isP("[") {
			p.open(p.tok.text)
			continue
		}
		if p.isP(")") || p.isP("]") {
			p.depth--
			p.advance()
			continue
		}
		if p.isP("}") {
			break
		}
		p.advance()
	}
}

// skipStatement consumes through the next ';' at the current depth.
func (p *parser) skipStatement() {
	p.skipValue("")
	if p.isP(";") {
		p.advance()
		return
	}
	p.fail(p.tok, "expected \";\", found %s", describe(p.tok))
}

func (p *parser) includeRefused() {
	p.fail(p.tok, "include is not supported: pass a keymap with its includes expanded")
}

// ---- keycodes -----------------------------------------------------------

func (p *parser) keycodes() {
	b := p.b
	for !p.isP("}") {
		switch {
		case p.isKw("include") || p.isKw("augment") || p.isKw("override") || p.isKw("replace"):
			if p.isKw("include") {
				p.includeRefused()
			}
			p.advance()
		case p.isKw("minimum") || p.isKw("maximum"):
			isMin := p.isKw("minimum")
			p.advance()
			p.expectP("=")
			v := p.integer()
			p.expectP(";")
			if v < 0 || v > maxKeycode {
				p.fail(p.tok, "keycode bound %d out of range", v)
			}
			if isMin {
				b.minKey, b.haveMin = v, true
			} else {
				b.maxKey, b.haveMax = v, true
			}
		case p.tok.kind == tKeyName:
			name := p.advance().text
			p.expectP("=")
			v := p.integer()
			at := p.tok
			p.expectP(";")
			if v < 0 || v > maxKeycode {
				p.fail(at, "keycode %d out of range", v)
			}
			b.names[name] = uint32(v)
		case p.isKw("alias"):
			p.advance()
			if p.tok.kind != tKeyName {
				p.fail(p.tok, "expected a key name, found %s", describe(p.tok))
			}
			a := p.advance().text
			p.expectP("=")
			if p.tok.kind != tKeyName {
				p.fail(p.tok, "expected a key name, found %s", describe(p.tok))
			}
			t := p.advance().text
			p.expectP(";")
			if len(b.aliases) >= maxAliases {
				p.fail(p.tok, "more than %d aliases", maxAliases)
			}
			b.aliases[a] = t
		case p.isKw("indicator"), p.isKw("virtual"):
			p.skipStatement()
		default:
			p.fail(p.tok, "unexpected %s in xkb_keycodes", describe(p.tok))
		}
	}
}

// ---- modifier expressions ----------------------------------------------

var realModNames = map[string]uint32{
	"shift": 1, "lock": 2, "control": 4, "ctrl": 4, "mod1": 8, "mod2": 16, "mod3": 32, "mod4": 64, "mod5": 128,
}

func (p *parser) declareVMods() {
	for {
		name := p.ident()
		if _, ok := realModNames[strings.ToLower(name)]; ok {
			p.fail(p.tok, "%q is a real modifier", name)
		}
		var real uint32
		hasMap := false
		if p.acceptP("=") {
			real = p.modsExpr(false)
			hasMap = true
		}
		idx, ok := p.b.vmods[name]
		if !ok {
			if len(p.b.vmodList) >= maxVMods {
				p.fail(p.tok, "more than %d virtual modifiers", maxVMods)
			}
			idx = len(p.b.vmodList)
			p.b.vmods[name] = idx
			p.b.vmodList = append(p.b.vmodList, name)
		}
		if hasMap {
			p.b.vmodDecl = append(p.b.vmodDecl, [2]uint32{uint32(idx), real})
		}
		if !p.acceptP(",") {
			break
		}
	}
	p.expectP(";")
}

// modsExpr parses a modifier set: names joined by + or |, - to remove, ~
// to complement, "none", "all"/"any", numbers and parentheses. Virtual
// modifier names yield their bit when allowV is true.
func (p *parser) modsExpr(allowV bool) uint32 {
	v := p.modsTerm(allowV)
	for {
		switch {
		case p.isP("+") || p.isP("|"):
			p.advance()
			v |= p.modsTerm(allowV)
		case p.isP("-"):
			p.advance()
			v &^= p.modsTerm(allowV)
		default:
			return v
		}
	}
}

func (p *parser) modsTerm(allowV bool) uint32 {
	switch {
	case p.isP("~") || p.isP("!"):
		p.advance()
		return ^p.modsTerm(allowV) & (realMods | p.allVBits())
	case p.isP("("):
		p.open("(")
		v := p.modsExpr(allowV)
		p.close(")")
		return v
	case p.tok.kind == tInt:
		v := p.advance().num
		return uint32(v) & realMods
	case p.tok.kind == tIdent:
		name := p.tok.text
		l := strings.ToLower(name)
		if m, ok := realModNames[l]; ok {
			p.advance()
			return m
		}
		switch l {
		case "none":
			p.advance()
			return 0
		case "all", "any":
			p.advance()
			return realMods | p.allVBits()
		}
		if idx, ok := p.b.vmods[name]; ok {
			at := p.advance()
			if !allowV {
				p.fail(at, "virtual modifier %q not allowed here", name)
			}
			return 1 << (8 + uint(idx))
		}
		p.fail(p.tok, "unknown modifier %q", name)
	}
	p.fail(p.tok, "expected a modifier, found %s", describe(p.tok))
	return 0
}

func (p *parser) allVBits() uint32 {
	var m uint32
	for i := range p.b.vmodList {
		m |= 1 << (8 + uint(i))
	}
	return m
}

// ---- types --------------------------------------------------------------

func parseLevel(p *parser) int {
	if p.tok.kind == tInt {
		v := p.advance().num
		if v < 1 || v > maxLevels {
			p.fail(p.tok, "level %d out of range", v)
		}
		return int(v) - 1
	}
	name := p.ident()
	if len(name) > 5 && strings.EqualFold(name[:5], "level") {
		n := 0
		for _, c := range name[5:] {
			if c < '0' || c > '9' || n > maxLevels {
				p.fail(p.tok, "bad level %q", name)
			}
			n = n*10 + int(c-'0')
		}
		if n >= 1 && n <= maxLevels {
			return n - 1
		}
	}
	p.fail(p.tok, "bad level %q", name)
	return 0
}

func (p *parser) types() {
	b := p.b
	for !p.isP("}") {
		switch {
		case p.isKw("include"):
			p.includeRefused()
		case p.isKw("virtual_modifiers"):
			p.advance()
			p.declareVMods()
		case p.isKw("type") || p.isKw("override") || p.isKw("augment") || p.isKw("replace"):
			if !p.isKw("type") {
				p.advance()
			}
			if !p.isKw("type") {
				p.fail(p.tok, "expected type")
			}
			p.advance()
			t := &rtype{name: p.str()}
			if len(b.types) >= maxTypes {
				p.fail(p.tok, "more than %d types", maxTypes)
			}
			p.open("{")
			for !p.isP("}") {
				switch {
				case p.isKw("modifiers"):
					p.advance()
					p.expectP("=")
					t.mods = p.modsExpr(true)
					p.expectP(";")
				case p.isKw("map") || p.isKw("preserve"):
					isMap := p.isKw("map")
					p.advance()
					p.open("[")
					m := p.modsExpr(true)
					p.close("]")
					p.expectP("=")
					if isMap {
						lvl := parseLevel(p)
						if len(t.entries) >= maxEntries {
							p.fail(p.tok, "more than %d entries in a type", maxEntries)
						}
						t.entries = append(t.entries, rentry{mods: m, level: lvl})
						if lvl+1 > t.maxLvl {
							t.maxLvl = lvl + 1
						}
					} else {
						pmods := p.modsExpr(true)
						for i := range t.entries {
							if t.entries[i].mods == m {
								t.entries[i].preserve = pmods
							}
						}
						t.entries = append(t.entries[:len(t.entries):len(t.entries)], rentry{mods: m, preserve: pmods, level: -1})
					}
					p.expectP(";")
				case p.isKw("level_name"):
					p.advance()
					p.open("[")
					lvl := parseLevel(p)
					p.close("]")
					p.expectP("=")
					p.str()
					p.expectP(";")
					if lvl+1 > t.maxLvl {
						t.maxLvl = lvl + 1
					}
				default:
					p.fail(p.tok, "unexpected %s in a type", describe(p.tok))
				}
			}
			p.close("}")
			p.expectP(";")
			// A preserve line that came before its map line is a pure
			// preserve record (level -1); fold it into the map entry.
			t.entries = foldPreserve(t.entries)
			b.types = append(b.types, t)
		default:
			p.fail(p.tok, "unexpected %s in xkb_types", describe(p.tok))
		}
	}
}

func foldPreserve(es []rentry) []rentry {
	var out []rentry
	for _, e := range es {
		if e.level >= 0 {
			out = append(out, e)
		}
	}
	for _, e := range es {
		if e.level < 0 {
			for i := range out {
				if out[i].mods == e.mods {
					out[i].preserve = e.preserve
				}
			}
		}
	}
	return out
}
