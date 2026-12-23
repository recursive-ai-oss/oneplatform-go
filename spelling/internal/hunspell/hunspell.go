// Package hunspell reads Hunspell dictionaries (an .aff affix file and a .dic word
// list, hunspell(5)) and answers whether a word is spelled right and what was
// likely meant.
package hunspell

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrDictionary is wrapped by every error about a file that is not a usable
// dictionary.
var ErrDictionary = errors.New("hunspell: not a usable dictionary")

// Bounds on a dictionary's files and on the work one word can ask for.
const (
	maxAffBytes  = 8 << 20
	maxDicBytes  = 64 << 20
	maxLine      = 64 << 10
	maxRules     = 200000
	maxWords     = 2000000
	maxWordRunes = 100
	maxSuggest   = 40 // runes of a word suggestions are made for
	maxCompound  = 64 // runes of a word taken apart as a compound
)

type affix struct {
	flag  string
	cross bool
	strip string
	add   string
	cond  []class
	more  []string // flags of the affixed word (twofold affixes)
}

// class is one position of an affix condition.
type class struct {
	any    bool
	negate bool
	set    string
}

// Dictionary is a loaded dictionary. It is safe for concurrent reads; Add is
// not safe beside them.
type Dictionary struct {
	words map[string][][]string // the flag sets a stem is listed with

	suffixes map[string][]affix // by the text added
	prefixes map[string][]affix

	flagKind  string
	aliases   [][]string
	latin     bool
	latin9    bool
	try       []rune
	rep       [][2]string
	iconv     [][2]string
	forbidden string
	needAffix string
	keepCase  string
	noSuggest string
	onlyComp  string
	compound  string
	compBegin string
	compMid   string
	compEnd   string
	compMin   int
	rules     int
}

// Parse reads a dictionary from its affix file and its word list.
func Parse(aff, dic io.Reader) (*Dictionary, error) {
	d := &Dictionary{words: map[string][][]string{}, suffixes: map[string][]affix{}, prefixes: map[string][]affix{}, compMin: 3}
	if err := d.readAff(aff); err != nil {
		return nil, err
	}
	if err := d.readDic(dic); err != nil {
		return nil, err
	}
	return d, nil
}

func lines(r io.Reader, limit int64) *bufio.Scanner {
	s := bufio.NewScanner(io.LimitReader(r, limit))
	s.Buffer(make([]byte, 4096), maxLine)
	return s
}

// decode turns a line of the file into UTF-8 by the encoding SET named.
func (d *Dictionary) decode(b []byte) string {
	if !d.latin {
		return strings.ToValidUTF8(string(b), "\uFFFD")
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
		if d.latin9 {
			switch c {
			case 0xa4:
				r[i] = '€'
			case 0xa6:
				r[i] = 'Š'
			case 0xa8:
				r[i] = 'š'
			case 0xb4:
				r[i] = 'Ž'
			case 0xb8:
				r[i] = 'ž'
			case 0xbc:
				r[i] = 'Œ'
			case 0xbd:
				r[i] = 'œ'
			case 0xbe:
				r[i] = 'Ÿ'
			}
		}
	}
	return string(r)
}

func (d *Dictionary) flags(s string) []string {
	if s == "" {
		return nil
	}
	if len(d.aliases) > 0 {
		if n, err := strconv.Atoi(s); err == nil {
			if n >= 1 && n <= len(d.aliases) {
				return d.aliases[n-1]
			}
			return nil
		}
	}
	return d.splitFlags(s)
}

func (d *Dictionary) splitFlags(s string) []string {
	var out []string
	switch d.flagKind {
	case "num":
		for _, f := range strings.Split(s, ",") {
			if f != "" {
				out = append(out, f)
			}
		}
	case "long":
		r := []rune(s)
		for i := 0; i+1 < len(r); i += 2 {
			out = append(out, string(r[i:i+2]))
		}
	default:
		for _, r := range s {
			out = append(out, string(r))
		}
	}
	return out
}

func (d *Dictionary) readAff(r io.Reader) error {
	s := lines(r, maxAffBytes)
	cross := map[string]bool{}
	aliasHeader := false
	first := true
	for s.Scan() {
		b := s.Bytes()
		if first {
			b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
			first = false
		}
		f := strings.Fields(d.decode(b))
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		arg := ""
		if len(f) > 1 {
			arg = f[1]
		}
		single := func(dst *string) {
			if fl := d.splitFlags(arg); len(fl) > 0 {
				*dst = fl[0]
			}
		}
		switch f[0] {
		case "SET":
			switch strings.ToUpper(strings.ReplaceAll(arg, "-", "")) {
			case "UTF8":
			case "ISO88591":
				d.latin = true
			case "ISO885915":
				d.latin, d.latin9 = true, true
			default:
				return fmt.Errorf("%w: encoding %q is not supported", ErrDictionary, arg)
			}
		case "FLAG":
			d.flagKind = arg
		case "TRY":
			d.try = []rune(arg)
			if len(d.try) > 100 {
				d.try = d.try[:100]
			}
		case "AF":
			if !aliasHeader {
				aliasHeader = true
				continue
			}
			if len(d.aliases) < maxRules {
				d.aliases = append(d.aliases, d.splitFlags(arg))
			}
		case "REP":
			if len(f) >= 3 && len(d.rep) < 1000 {
				d.rep = append(d.rep, [2]string{f[1], strings.ReplaceAll(f[2], "_", " ")})
			}
		case "ICONV":
			if len(f) >= 3 && len(d.iconv) < 200 {
				d.iconv = append(d.iconv, [2]string{f[1], f[2]})
			}
		case "FORBIDDENWORD":
			single(&d.forbidden)
		case "NEEDAFFIX", "PSEUDOROOT":
			single(&d.needAffix)
		case "KEEPCASE":
			single(&d.keepCase)
		case "NOSUGGEST":
			single(&d.noSuggest)
		case "ONLYINCOMPOUND":
			single(&d.onlyComp)
		case "COMPOUNDFLAG":
			single(&d.compound)
		case "COMPOUNDBEGIN":
			single(&d.compBegin)
		case "COMPOUNDMIDDLE":
			single(&d.compMid)
		case "COMPOUNDEND", "COMPOUNDLAST":
			single(&d.compEnd)
		case "COMPOUNDMIN":
			if n, err := strconv.Atoi(arg); err == nil && n > 0 {
				d.compMin = n
			}
		case "PFX", "SFX":
			if len(f) < 4 {
				continue
			}
			flags := d.splitFlags(arg)
			if len(flags) == 0 {
				continue
			}
			flag := flags[0]
			key := f[0] + flag
			// The header is "SFX flag Y count"; rules are "SFX flag strip add cond".
			if _, seen := cross[key]; !seen {
				cross[key] = f[2] == "Y"
				if _, err := strconv.Atoi(f[3]); err == nil {
					continue
				}
			}
			if d.rules++; d.rules > maxRules {
				return fmt.Errorf("%w: more than %d affix rules", ErrDictionary, maxRules)
			}
			a := affix{flag: flag, cross: cross[key], strip: f[2]}
			add, more, _ := strings.Cut(f[3], "/")
			a.add, a.more = add, d.flags(more)
			if a.strip == "0" {
				a.strip = ""
			}
			if a.add == "0" {
				a.add = ""
			}
			if len(f) > 4 && f[4] != "." {
				a.cond = parseCondition(f[4])
			}
			if f[0] == "PFX" {
				d.prefixes[a.add] = append(d.prefixes[a.add], a)
			} else {
				d.suffixes[a.add] = append(d.suffixes[a.add], a)
			}
		}
	}
	if err := s.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrDictionary, err)
	}
	return nil
}

func parseCondition(s string) []class {
	var out []class
	r := []rune(s)
	for i := 0; i < len(r) && len(out) < 64; i++ {
		switch r[i] {
		case '.':
			out = append(out, class{any: true})
		case '[':
			c := class{}
			i++
			if i < len(r) && r[i] == '^' {
				c.negate = true
				i++
			}
			start := i
			for i < len(r) && r[i] != ']' {
				i++
			}
			c.set = string(r[start:i])
			out = append(out, c)
		default:
			out = append(out, class{set: string(r[i])})
		}
	}
	return out
}

func (c class) match(r rune) bool {
	return c.any || strings.ContainsRune(c.set, r) != c.negate
}

func (d *Dictionary) readDic(r io.Reader) error {
	s := lines(r, maxDicBytes)
	first := true
	n := 0
	for s.Scan() {
		line := d.decode(s.Bytes())
		if first {
			first = false
			line = strings.TrimPrefix(line, "\ufeff")
			// The first line is the approximate number of words.
			if _, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
				continue
			}
		}
		if i := strings.IndexByte(line, '\t'); i >= 0 {
			line = line[:i] // morphological fields
		}
		// A space starts morphological fields too, unless it belongs to the word.
		if i := strings.Index(line, " "); i >= 0 && (strings.Contains(line[i:], ":") || strings.TrimSpace(line[i:]) == "") {
			line = line[:i]
		}
		if line == "" {
			continue
		}
		word, flags := splitEntry(line)
		if word == "" {
			continue
		}
		if n++; n > maxWords {
			return fmt.Errorf("%w: more than %d words", ErrDictionary, maxWords)
		}
		d.words[word] = append(d.words[word], d.flags(flags))
	}
	if err := s.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrDictionary, err)
	}
	if n == 0 {
		return fmt.Errorf("%w: no words", ErrDictionary)
	}
	return nil
}

// splitEntry cuts "word/flags"; "\/" is a slash of the word.
func splitEntry(line string) (word, flags string) {
	for i := 1; i < len(line); i++ {
		if line[i] == '/' && line[i-1] != '\\' {
			word, flags = line[:i], line[i+1:]
			return strings.ReplaceAll(word, `\/`, "/"), flags
		}
	}
	return strings.ReplaceAll(line, `\/`, "/"), ""
}

// Add puts a word in the dictionary, as a personal word list does.
func (d *Dictionary) Add(word string) {
	if word != "" && utf8.RuneCountInString(word) <= maxWordRunes {
		d.words[word] = append(d.words[word], nil)
	}
}

func (d *Dictionary) input(w string) string {
	for _, c := range d.iconv {
		w = strings.ReplaceAll(w, c[0], c[1])
	}
	return w
}

// Check reports whether word is spelled right. A capitalised or upper case
// word is right when the dictionary has it in lower case. A word longer than
// any real one is taken as right, so it is never marked.
func (d *Dictionary) Check(word string) bool {
	if utf8.RuneCountInString(word) > maxWordRunes {
		return true
	}
	w := d.input(word)
	if ok, forbidden := d.exact(w, false); ok || forbidden {
		return ok
	}
	lower := strings.ToLower(w)
	title := titleCase(lower)
	switch {
	case w == strings.ToUpper(w) && w != lower:
		for _, v := range []string{lower, title} {
			if ok, _ := d.exact(v, true); ok {
				return true
			}
		}
	case w == title && w != lower:
		if ok, _ := d.exact(lower, true); ok {
			return true
		}
	}
	// "rock-and-roll": every part on its own.
	if parts := strings.Split(w, "-"); len(parts) > 1 {
		for _, p := range parts {
			if p != "" && !d.Check(p) {
				return false
			}
		}
		return true
	}
	return false
}

func titleCase(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// stem reports whether word is listed with every flag of need, and may stand
// with these flags.
func (d *Dictionary) stem(word string, folded bool, need ...string) bool {
next:
	for _, flags := range d.words[word] {
		if d.has(flags, d.forbidden) || d.has(flags, d.onlyComp) || folded && d.has(flags, d.keepCase) {
			continue
		}
		for _, f := range need {
			if f != "" && !slices.Contains(flags, f) {
				continue next
			}
		}
		return true
	}
	return false
}

func (d *Dictionary) has(flags []string, f string) bool { return f != "" && slices.Contains(flags, f) }

// exact checks a word in one spelling of its case.
func (d *Dictionary) exact(w string, folded bool) (ok, forbidden bool) {
	for _, flags := range d.words[w] {
		if d.has(flags, d.forbidden) {
			return false, true
		}
		if !d.has(flags, d.needAffix) && !d.has(flags, d.onlyComp) && !(folded && d.has(flags, d.keepCase)) {
			return true, false
		}
	}
	if d.suffixed(w, folded, "", "") || d.prefixed(w, folded) || d.compounded(w) {
		return true, false
	}
	return false, false
}

// apply undoes an affix rule: the stem the word would have come from.
func apply(a affix, word string, prefix bool) (string, bool) {
	var stem string
	if prefix {
		stem = a.strip + word[len(a.add):]
	} else {
		stem = word[:len(word)-len(a.add)] + a.strip
	}
	if stem == "" {
		return "", false
	}
	if len(a.cond) > 0 {
		r := []rune(stem)
		if len(r) < len(a.cond) {
			return "", false
		}
		if !prefix {
			r = r[len(r)-len(a.cond):]
		}
		for i, c := range a.cond {
			if !c.match(r[i]) {
				return "", false
			}
		}
	}
	return stem, true
}

// suffixed looks for a stem the word is a suffixed form of. also is a flag the
// stem must carry besides (a prefix's, for a cross product).
func (d *Dictionary) suffixed(w string, folded bool, also, outer string) bool {
	for i := len(w); i >= 0; i-- {
		if i < len(w) && !utf8.RuneStart(w[i]) {
			continue
		}
		for _, a := range d.suffixes[w[i:]] {
			if also != "" && !a.cross {
				continue
			}
			// outer is the flag of the suffix outside this one, which this
			// one must allow.
			if outer != "" && !slices.Contains(a.more, outer) {
				continue
			}
			stem, ok := apply(a, w, false)
			if !ok {
				continue
			}
			if d.stem(stem, folded, a.flag, also) {
				return true
			}
			if outer == "" && d.suffixed(stem, folded, also, a.flag) {
				return true
			}
		}
	}
	return false
}

func (d *Dictionary) prefixed(w string, folded bool) bool {
	for i := 0; i <= len(w); i++ {
		if i < len(w) && !utf8.RuneStart(w[i]) {
			continue
		}
		for _, a := range d.prefixes[w[:i]] {
			stem, ok := apply(a, w, true)
			if !ok {
				continue
			}
			if d.stem(stem, folded, a.flag) || a.cross && d.suffixed(stem, folded, a.flag, "") {
				return true
			}
		}
	}
	return false
}

// compounded checks a word made of listed words marked for compounding.
func (d *Dictionary) compounded(w string) bool {
	r := []rune(w)
	if d.compound == "" && d.compBegin == "" || len(r) > maxCompound {
		return false
	}
	// rest[i] says r[i:] can follow a first part: it is a last part, or a
	// middle part with such a rest after it. Each pair of positions is looked
	// at once, whatever the dictionary says.
	rest := make([]bool, len(r)+1)
	for i := len(r) - d.compMin; i >= d.compMin; i-- {
		rest[i] = d.part(string(r[i:]), d.compEnd)
		for j := i + d.compMin; !rest[i] && j <= len(r)-d.compMin; j++ {
			rest[i] = rest[j] && d.part(string(r[i:j]), d.compMid)
		}
	}
	for i := d.compMin; i <= len(r)-d.compMin; i++ {
		if rest[i] && d.part(string(r[:i]), d.compBegin) {
			return true
		}
	}
	return false
}

func (d *Dictionary) part(w, position string) bool {
	for _, flags := range d.words[w] {
		if d.has(flags, d.compound) || d.has(flags, position) {
			return true
		}
	}
	return false
}

// Suggest returns up to max words that were likely meant, closest first: the
// dictionary's replacement table, then one swap, substitution, omission or
// insertion, then a missing space.
func (d *Dictionary) Suggest(word string, max int) []string {
	r := []rune(d.input(word))
	if len(r) == 0 || len(r) > maxSuggest || max <= 0 {
		return nil
	}
	w := string(r)
	var out []string
	seen := map[string]bool{w: true}
	offer := func(c string) bool {
		if !seen[c] {
			seen[c] = true
			if d.Check(c) && !d.unsuggestable(c) {
				out = append(out, c)
			}
		}
		return len(out) >= max
	}
	for _, rep := range d.rep {
		from := strings.Trim(rep[0], "^$")
		if from == "" {
			continue
		}
		for i := 0; ; {
			j := strings.Index(w[i:], from)
			if j < 0 {
				break
			}
			i += j
			if offer(w[:i] + rep[1] + w[i+len(from):]) {
				return out
			}
			i += len(from)
		}
	}
	try := d.try
	if len(try) == 0 {
		try = []rune("esianrtolcdugmphbyfvkwzxjq")
	}
	for i := 0; i+1 < len(r); i++ {
		c := slices.Clone(r)
		c[i], c[i+1] = c[i+1], c[i]
		if offer(string(c)) {
			return out
		}
	}
	for i := range r {
		for _, t := range try {
			c := slices.Clone(r)
			c[i] = t
			if offer(string(c)) {
				return out
			}
		}
	}
	for i := range r {
		if offer(string(r[:i]) + string(r[i+1:])) {
			return out
		}
	}
	for i := 0; i <= len(r); i++ {
		for _, t := range try {
			if offer(string(r[:i]) + string(t) + string(r[i:])) {
				return out
			}
		}
	}
	for i := 2; i < len(r)-1; i++ {
		a, b := string(r[:i]), string(r[i:])
		if d.Check(a) && d.Check(b) {
			out = append(out, a+" "+b)
			if len(out) >= max {
				break
			}
		}
	}
	return out
}

func (d *Dictionary) unsuggestable(w string) bool {
	for _, flags := range d.words[w] {
		if d.has(flags, d.noSuggest) {
			return true
		}
	}
	return false
}
