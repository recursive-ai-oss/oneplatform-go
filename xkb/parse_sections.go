package xkb

import "strings"

// ---- actions ------------------------------------------------------------

var actionKinds = map[string]actionKind{
	"noaction": actNone, "setmods": actSetMods, "latchmods": actLatchMods, "lockmods": actLockMods,
	"setgroup": actSetGroup, "latchgroup": actLatchGroup, "lockgroup": actLockGroup,
	"movepointer": actOther, "moveptr": actOther, "ptrbtn": actOther, "pointerbutton": actOther,
	"lockptrbtn": actOther, "lockpointerbutton": actOther, "lockptrbutton": actOther, "lockpointerbtn": actOther,
	"setptrdflt": actOther, "setpointerdefault": actOther, "isolock": actOther, "terminate": actOther,
	"terminateserver": actOther, "switchscreen": actOther, "setcontrols": actOther, "lockcontrols": actOther,
	"actionmessage": actOther, "messageaction": actOther, "redirectkey": actOther, "redirect": actOther,
	"devbtn": actOther, "devicebtn": actOther, "devicebutton": actOther, "lockdevbtn": actOther,
	"lockdevicebtn": actOther, "lockdevicebutton": actOther, "devval": actOther, "devicevaluator": actOther,
	"private": actOther,
}

func (p *parser) parseBool() bool {
	switch {
	case p.tok.kind == tInt:
		return p.advance().num != 0
	case p.tok.kind == tIdent:
		switch strings.ToLower(p.tok.text) {
		case "yes", "true", "on":
			p.advance()
			return true
		case "no", "false", "off":
			p.advance()
			return false
		}
	}
	p.fail(p.tok, "expected yes or no, found %s", describe(p.tok))
	return false
}

func (p *parser) action() *action {
	nameTok := p.tok
	l := strings.ToLower(p.ident())
	kind, ok := actionKinds[l]
	if !ok {
		p.fail(nameTok, "unknown action %q", nameTok.text)
	}
	a := &action{kind: kind}
	p.open("(")
	for !p.isP(")") {
		neg := p.acceptP("!")
		key := strings.ToLower(p.ident())
		if p.isP("[") { // data[0] = ...
			p.open("[")
			p.skipValue("]")
			p.close("]")
		}
		hasVal := p.acceptP("=")
		flag := func() bool {
			if neg {
				return false
			}
			if hasVal {
				return p.parseBool()
			}
			return true
		}
		switch key {
		case "modifiers", "mods":
			if !hasVal {
				p.fail(p.tok, "modifiers needs a value")
			}
			if p.tok.kind == tIdent && (strings.EqualFold(p.tok.text, "modmapmods") || strings.EqualFold(p.tok.text, "usemodmapmods")) {
				p.advance()
				a.useModMapMods = true
			} else {
				a.mods = p.modsExpr(true)
			}
		case "group":
			if !hasVal {
				p.fail(p.tok, "group needs a value")
			}
			a.group, a.groupAbs = p.groupValue()
		case "clearlocks":
			a.clearLocks = flag()
		case "latchtolock":
			a.latchToLock = flag()
		case "locknolock", "nolock":
			a.noLock = flag()
		case "locknounlock", "nounlock":
			a.noUnlock = flag()
		default:
			if hasVal {
				p.skipValue(")")
			}
		}
		if !p.acceptP(",") {
			break
		}
	}
	p.close(")")
	return a
}

// groupValue reads "+1", "-1", "2" or "Group2". Relative values keep their
// sign; absolute ones are zero based.
func (p *parser) groupValue() (n int, abs bool) {
	if p.tok.kind == tIdent {
		g := p.groupIndexFromName(p.ident())
		return g, true
	}
	rel := p.isP("+") || p.isP("-")
	v := p.integer()
	if v < -maxGroups || v > maxGroups {
		p.fail(p.tok, "group %d out of range", v)
	}
	if rel {
		return int(v), false
	}
	if v < 1 {
		p.fail(p.tok, "group %d out of range", v)
	}
	return int(v) - 1, true
}

func (p *parser) groupIndexFromName(name string) int {
	if len(name) > 5 && strings.EqualFold(name[:5], "group") {
		n := 0
		for _, c := range name[5:] {
			if c < '0' || c > '9' {
				n = -1
				break
			}
			n = n*10 + int(c-'0')
			if n > maxGroups {
				break
			}
		}
		if n >= 1 && n <= maxGroups {
			return n - 1
		}
	}
	p.fail(p.tok, "bad group %q", name)
	return 0
}

// groupRef reads "[GroupN]" (or "[N]").
func (p *parser) groupRef() int {
	p.open("[")
	var g int
	if p.tok.kind == tInt {
		v := p.advance().num
		if v < 1 || v > maxGroups {
			p.fail(p.tok, "group %d out of range", v)
		}
		g = int(v) - 1
	} else {
		g = p.groupIndexFromName(p.ident())
	}
	p.close("]")
	return g
}

// ---- compat -------------------------------------------------------------

func (p *parser) interpField(ri *rinterp) {
	field := strings.ToLower(p.ident())
	p.expectP("=")
	switch field {
	case "action":
		ri.act = p.action()
	case "virtualmodifier", "virtualmod":
		name := p.ident()
		idx, ok := p.b.vmods[name]
		if !ok {
			p.fail(p.tok, "unknown virtual modifier %q", name)
		}
		ri.vmod = idx
	case "usemodmapmods":
		v := strings.ToLower(p.ident())
		switch v {
		case "level1", "levelone":
			ri.levelOne = true
		case "anylevel", "any":
			ri.levelOne = false
		default:
			p.fail(p.tok, "bad useModMapMods value %q", v)
		}
	case "repeat":
		ri.repeat = p.parseBool()
	case "locking", "allowexplicit":
		p.parseBool()
	default:
		p.fail(p.tok, "unknown interpret field %q", field)
	}
}

func (p *parser) compat() {
	b := p.b
	for !p.isP("}") {
		switch {
		case p.isKw("include"):
			p.includeRefused()
		case p.isKw("virtual_modifiers"):
			p.advance()
			p.declareVMods()
		case p.isKw("indicator") || p.isKw("group"):
			p.skipStatement()
		case p.isKw("augment") || p.isKw("override") || p.isKw("replace") || p.isKw("default"):
			p.advance()
		case p.isKw("interpret"):
			p.advance()
			if p.acceptP(".") {
				p.interpField(&b.defInterp)
				p.expectP(";")
				continue
			}
			ri := b.defInterp
			ri.act = nil
			unknown := false
			switch {
			case p.tok.kind == tIdent && strings.EqualFold(p.tok.text, "any"):
				p.advance()
				ri.any = true
			case p.tok.kind == tIdent:
				name := p.tok
				s, ok := ParseKeysym(name.text)
				// An interpretation of a keysym this table does not have can
				// match no key: it is read and dropped.
				unknown = !ok
				p.advance()
				ri.sym = s
			case p.tok.kind == tInt:
				ri.sym = p.intKeysym()
			default:
				p.fail(p.tok, "expected a keysym, found %s", describe(p.tok))
			}
			ri.op, ri.mods = matchAnyOrNone, realMods
			if p.acceptP("+") {
				ri.op = matchAnyOrNone
				if p.tok.kind == tIdent {
					if op, ok := matchOps[strings.ToLower(p.tok.text)]; ok {
						p.advance()
						ri.op = op
						p.open("(")
						ri.mods = p.modsExpr(true)
						p.close(")")
					} else {
						ri.mods = p.modsExpr(true)
					}
				} else {
					ri.mods = p.modsExpr(true)
				}
			}
			ri.mods &= realMods // interprets match real modifiers
			p.open("{")
			for !p.isP("}") {
				p.interpField(&ri)
				p.expectP(";")
			}
			p.close("}")
			p.expectP(";")
			if unknown {
				continue
			}
			if len(b.interps) >= maxInterprets {
				p.fail(p.tok, "more than %d interpret statements", maxInterprets)
			}
			b.interps = append(b.interps, &ri)
		default:
			p.fail(p.tok, "unexpected %s in xkb_compat", describe(p.tok))
		}
	}
}

var matchOps = map[string]matchOp{
	"anyofornone": matchAnyOrNone, "anyof": matchAnyOf, "noneof": matchNoneOf, "allof": matchAllOf, "exactly": matchExactly,
}

func (p *parser) intKeysym() Keysym {
	v := p.advance().num
	if v >= 0 && v <= 9 {
		return Keysym('0' + v)
	}
	if v < 0 || v > maxKeysym {
		p.fail(p.tok, "keysym %d out of range", v)
	}
	return Keysym(v)
}

// ---- symbols ------------------------------------------------------------

func (p *parser) keysym() Keysym {
	switch p.tok.kind {
	case tInt:
		return p.intKeysym()
	case tIdent:
		t := p.advance()
		// A compositor's keymap may name keysyms newer than the table here.
		// Such a level has no symbol; the rest of the keymap still works.
		s, _ := ParseKeysym(t.text)
		return s
	}
	p.fail(p.tok, "expected a keysym, found %s", describe(p.tok))
	return 0
}

func (p *parser) symbolList() [][]Keysym {
	p.open("[")
	var out [][]Keysym
	for !p.isP("]") {
		if len(out) >= maxLevels {
			p.fail(p.tok, "more than %d levels", maxLevels)
		}
		if p.isP("{") {
			p.open("{")
			var lv []Keysym
			for !p.isP("}") {
				if len(lv) >= maxLevelSyms {
					p.fail(p.tok, "more than %d keysyms in a level", maxLevelSyms)
				}
				if s := p.keysym(); s != NoSymbol {
					lv = append(lv, s)
				}
				if !p.acceptP(",") {
					break
				}
			}
			p.close("}")
			out = append(out, lv)
		} else {
			s := p.keysym()
			if s == NoSymbol {
				out = append(out, nil)
			} else {
				out = append(out, []Keysym{s})
			}
		}
		if !p.acceptP(",") {
			break
		}
	}
	p.close("]")
	return out
}

func (p *parser) actionList() []*action {
	p.open("[")
	var out []*action
	for !p.isP("]") {
		if len(out) >= maxLevels {
			p.fail(p.tok, "more than %d levels", maxLevels)
		}
		if p.isP("{") {
			p.open("{")
			var first *action
			n := 0
			for !p.isP("}") {
				a := p.action()
				if n == 0 {
					first = a
				}
				n++
				if !p.acceptP(",") {
					break
				}
			}
			p.close("}")
			out = append(out, first)
		} else {
			out = append(out, p.action())
		}
		if !p.acceptP(",") {
			break
		}
	}
	p.close("]")
	return out
}

func (rk *rkey) group(g int) *rgroup {
	if rk.groups[g] == nil {
		rk.groups[g] = &rgroup{}
		if g+1 > rk.nGroups {
			rk.nGroups = g + 1
		}
	}
	return rk.groups[g]
}

func (p *parser) keyBody(rk *rkey, defType string, defTypeGp *[maxGroups]string) {
	next := 0
	p.open("{")
	for !p.isP("}") {
		switch {
		case p.isP("["):
			if next >= maxGroups {
				p.fail(p.tok, "more than %d layouts in a key", maxGroups)
			}
			rk.group(next).levels = p.symbolList()
			next++
		case p.isKw("symbols"):
			p.advance()
			g := p.groupRef()
			p.expectP("=")
			rk.group(g).levels = p.symbolList()
		case p.isKw("actions"):
			p.advance()
			g := p.groupRef()
			p.expectP("=")
			rk.group(g).actions = p.actionList()
			rk.hasActions = true
		case p.isKw("type"):
			p.advance()
			if p.isP("[") {
				g := p.groupRef()
				p.expectP("=")
				rk.group(g).typ = p.str()
			} else {
				p.expectP("=")
				rk.typeAll = p.str()
			}
		case p.isKw("repeat") || p.isKw("repeating"):
			p.advance()
			p.expectP("=")
			rk.hasRepeat = true
			if p.isKw("default") {
				p.advance()
				rk.hasRepeat = false
			} else {
				rk.repeat = p.parseBool()
			}
		case p.isKw("vmods") || p.isKw("virtualmods") || p.isKw("virtualmodifiers"):
			p.advance()
			p.expectP("=")
			rk.vmodmap |= p.modsExpr(true) &^ realMods
		case p.isKw("groupswrap"):
			p.advance()
			p.expectP("=")
			rk.clamp = !p.parseBool()
		case p.isKw("groupsclamp"):
			p.advance()
			p.expectP("=")
			rk.clamp = p.parseBool()
		case p.isKw("groupsredirect"):
			p.advance()
			p.expectP("=")
			rk.redirect = int(p.integer())
		default:
			if p.tok.kind == tIdent {
				// locks, overlay1, overlay2, radiogroup, allownone, permanent...
				p.advance()
				if p.acceptP("=") {
					p.skipValue("}")
				}
			} else {
				p.fail(p.tok, "unexpected %s in a key", describe(p.tok))
			}
		}
		if !p.acceptP(",") {
			break
		}
	}
	p.close("}")
}

func (p *parser) symbols() {
	b := p.b
	for !p.isP("}") {
		switch {
		case p.isKw("include"):
			p.includeRefused()
		case p.isKw("virtual_modifiers"):
			p.advance()
			p.declareVMods()
		case p.isKw("name"):
			p.advance()
			g := p.groupRef()
			p.expectP("=")
			b.groupNames[g] = p.str()
			p.expectP(";")
		case p.isKw("replace") || p.isKw("override") || p.isKw("augment") || p.isKw("default") || p.isKw("partial"):
			p.advance()
		case p.isKw("key"):
			p.advance()
			if p.acceptP(".") {
				field := strings.ToLower(p.ident())
				if field == "type" {
					if p.isP("[") {
						g := p.groupRef()
						p.expectP("=")
						b.defaultTypeGp[g] = p.str()
					} else {
						p.expectP("=")
						b.defaultType = p.str()
					}
					p.expectP(";")
				} else {
					p.expectP("=")
					p.skipStatement()
				}
				continue
			}
			if p.tok.kind != tKeyName {
				p.fail(p.tok, "expected a key name, found %s", describe(p.tok))
			}
			nameTok := p.advance()
			rk := b.keyIdx[nameTok.text]
			if rk == nil {
				rk = &rkey{name: nameTok.text}
				if len(b.keys) >= maxKeycode {
					p.fail(nameTok, "too many keys")
				}
				b.keyIdx[nameTok.text] = rk
				b.keys = append(b.keys, rk)
			}
			p.keyBody(rk, b.defaultType, &b.defaultTypeGp)
			p.expectP(";")
		case p.isKw("modifier_map"):
			p.advance()
			var mods uint32
			vm := false
			name := p.tok
			l := strings.ToLower(p.ident())
			if m, ok := realModNames[l]; ok {
				mods = m
			} else if idx, ok := b.vmods[name.text]; ok {
				mods, vm = 1<<(8+uint(idx)), true
			} else {
				p.fail(name, "unknown modifier %q", name.text)
			}
			_ = vm
			mm := rmodmap{mods: mods}
			p.open("{")
			for !p.isP("}") {
				if p.tok.kind != tKeyName {
					p.fail(p.tok, "expected a key name, found %s", describe(p.tok))
				}
				mm.keys = append(mm.keys, p.advance().text)
				if len(mm.keys) > maxKeycode {
					p.fail(p.tok, "too many keys")
				}
				if !p.acceptP(",") {
					break
				}
			}
			p.close("}")
			p.expectP(";")
			b.modmaps = append(b.modmaps, mm)
		default:
			p.fail(p.tok, "unexpected %s in xkb_symbols", describe(p.tok))
		}
	}
}
