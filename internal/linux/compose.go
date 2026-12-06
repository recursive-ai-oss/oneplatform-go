//go:build linux

package linux

import (
	_ "embed"
	"strings"
	"sync"

	"recursiveai.org/go/oneplatform/xkb"
)

// compose.txt holds the Compose(5) sequences that begin with Multi_key or a
// dead key, as "keysym keysym ...<TAB>result" lines (the X.org en_US.UTF-8
// Compose data, MIT licence; see COMPOSE_SOURCE.md).
//
//go:embed compose.txt
var composeData string

type composeTable struct {
	full   map[string]string // sequence -> composed text
	prefix map[string]bool   // proper prefixes of a sequence
}

var (
	composeOnce sync.Once
	composeTab  composeTable
)

func seqKey(syms []uint32) string {
	var sb strings.Builder
	for _, s := range syms {
		sb.WriteString(string(rune(s>>16)) + string(rune(s&0xffff)))
	}
	return sb.String()
}

func loadCompose() *composeTable {
	composeOnce.Do(func() {
		composeTab = composeTable{full: map[string]string{}, prefix: map[string]bool{}}
		for _, line := range strings.Split(composeData, "\n") {
			names, res, ok := strings.Cut(line, "\t")
			if !ok {
				continue
			}
			var seq []uint32
			good := true
			for _, n := range strings.Fields(names) {
				ks, ok := xkb.ParseKeysym(n)
				if !ok {
					good = false
					break
				}
				seq = append(seq, uint32(ks))
			}
			if !good || len(seq) == 0 {
				continue
			}
			composeTab.full[seqKey(seq)] = res
			for i := 1; i < len(seq); i++ {
				composeTab.prefix[seqKey(seq[:i])] = true
			}
		}
	})
	return &composeTab
}

const (
	keysymMultiKey = 0xff20
	keysymDeadMin  = 0xfe50
	keysymDeadMax  = 0xfe8f
)

// isModifierSym reports keysyms of keys that never take part in a sequence.
func isModifierSym(s uint32) bool {
	return s >= 0xffe1 && s <= 0xffee || s == keysymLevel3 || s == keysymModeSw || s == keysymNumLock || s == 0xfe11
}

// composer turns key presses into text with dead keys and a Compose key: a
// dead key or Multi_key starts a sequence, which ends with the composed text,
// or is dropped when no sequence matches.
type composer struct{ seq []uint32 }

// feed takes the keysym a press resolved to and the text it types; it returns
// the text to deliver.
func (c *composer) feed(sym uint32, text string) string {
	if isModifierSym(sym) {
		return ""
	}
	dead := sym == keysymMultiKey || sym >= keysymDeadMin && sym <= keysymDeadMax
	if len(c.seq) == 0 && !dead {
		return text
	}
	t := loadCompose()
	c.seq = append(c.seq, sym)
	k := seqKey(c.seq)
	if res, ok := t.full[k]; ok {
		c.seq = c.seq[:0]
		return res
	}
	if t.prefix[k] {
		return ""
	}
	// No such sequence: drop it, but a plain key that ended it still types.
	c.seq = c.seq[:0]
	if !dead {
		return text
	}
	return ""
}

func (c *composer) reset() { c.seq = c.seq[:0] }
