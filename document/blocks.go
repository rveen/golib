package document

// Block structure, following CommonMark for headers (ATX and setext),
// thematic breaks, paragraphs, lists and block quotes. The extensions of this
// dialect (header attributes, titles, definitions, commands, data blocks,
// tables, TOON tables) are kept.
//
// Block quotes and list items are containers: their content is cut out of
// the source, parsed as a document of its own and grafted into the graph
// below the container node.
//
// Graph:
//
//	!h      level text #key !type
//	!p      text
//	!hr
//	!q      blocks...
//	!ul     !li blocks... | !loose
//	!ol     [!start N] !li blocks... | !loose
//	!math   tex

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/rveen/golib/eventhandler"
	"github.com/rveen/golib/parser"
)

type lineKind int

const (
	kText lineKind = iota
	kBlank
	kHeader
	kFence
	kQuote
	kHR
	kBullet
	kOrdered
	kTable
	kMath
)

// block parses one block at p.Ix. It returns false at the end of the input.
func block(p *parser.Parser) bool {

	var l string
	for {
		s, next, ok := peekLine(p)
		if !ok {
			return false
		}
		if !isBlank(s) {
			l = s
			break
		}
		p.Ix = next
	}

	// Extensions of this dialect, recognized in the first column only
	switch l[0] {
	case ':':
		definition(p)
		return true
	case '.':
		command(p)
		return true
	case '{':
		data(p)
		return true
	}

	switch classify(l) {
	case kHR:
		_, next, _ := peekLine(p)
		p.Ix = next
		p.Emit("!hr")
	case kHeader:
		skipIndent(p)
		header(p)
	case kFence:
		skipIndent(p)
		code(p)
	case kQuote:
		quote(p)
	case kBullet, kOrdered:
		list(p)
	case kTable:
		skipIndent(p)
		table(p)
	case kMath:
		if !mathBlock(p) {
			paragraph(p, "!p", "")
		}
	default:
		if !ttable(p) {
			paragraph(p, "!p", "")
		}
	}

	return true
}

// peekLine returns the line at p.Ix without its line ending, and the index
// of the next line. It does not consume it.
func peekLine(p *parser.Parser) (string, int, bool) {
	if p.Ix >= len(p.Buf) {
		return "", p.Ix, false
	}
	var s string
	var next int
	if i := bytes.IndexByte(p.Buf[p.Ix:], '\n'); i < 0 {
		s = string(p.Buf[p.Ix:])
		next = len(p.Buf)
	} else {
		s = string(p.Buf[p.Ix : p.Ix+i])
		next = p.Ix + i + 1
	}
	return strings.TrimSuffix(s, "\r"), next, true
}

func skipIndent(p *parser.Parser) {
	for i := 0; i < 3 && p.Ix < len(p.Buf) && (p.Buf[p.Ix] == ' ' || p.Buf[p.Ix] == '\t'); i++ {
		p.Ix++
	}
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

// expandLead replaces the tabs in the indentation of s by spaces, to the next
// multiple of 4.
func expandLead(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	i := 0
	for ; i < len(s); i++ {
		if s[i] == ' ' {
			b.WriteByte(' ')
			col++
		} else if s[i] == '\t' {
			n := 4 - col%4
			b.WriteString(strings.Repeat(" ", n))
			col += n
		} else {
			break
		}
	}
	b.WriteString(s[i:])
	return b.String()
}

// indent returns the number of leading spaces of s (tabs already expanded).
func indent(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func classify(l string) lineKind {
	if isBlank(l) {
		return kBlank
	}
	e := expandLead(l)
	ind := indent(e)
	if ind > 3 {
		return kText
	}
	t := e[ind:]

	switch {
	case isHR(t):
		return kHR
	case isATX(t):
		return kHeader
	case strings.HasPrefix(t, "```"):
		return kFence
	case t[0] == '>':
		return kQuote
	case t[0] == '|':
		return kTable
	case isMathOpen(t):
		return kMath
	}
	if m, ok := listMarker(e); ok {
		if m.ordered {
			return kOrdered
		}
		return kBullet
	}
	return kText
}

// interrupts reports whether line l ends a paragraph that it follows (the
// line is not a lazy continuation of the paragraph).
func interrupts(l string) bool {
	switch classify(l) {
	case kBlank, kHeader, kFence, kQuote, kHR, kTable, kMath:
		return true
	case kBullet:
		m, _ := listMarker(expandLead(l))
		return m.content != ""
	case kOrdered:
		m, _ := listMarker(expandLead(l))
		return m.content != "" && m.start == 1
	}
	return false
}

// isHR: three or more '-', '*' or '_', and nothing else but spaces.
func isHR(t string) bool {
	var c byte
	n := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case ' ', '\t':
		case '-', '*', '_':
			if c != 0 && t[i] != c {
				return false
			}
			c = t[i]
			n++
		default:
			return false
		}
	}
	return n >= 3
}

// isATX: 1 to 6 '#', an optional '!' (title), and then a space or the end of
// the line.
func isATX(t string) bool {
	n := 0
	for n < len(t) && t[n] == '#' {
		n++
	}
	if n == 0 || n > 6 {
		return false
	}
	if n < len(t) && t[n] == '!' {
		n++
	}
	return n == len(t) || t[n] == ' ' || t[n] == '\t'
}

// isMathOpen: "$$" at the start of the line, either not closed on the line
// or closed at its end. "$$x$$ and more" is a paragraph.
func isMathOpen(t string) bool {
	if !strings.HasPrefix(t, "$$") {
		return false
	}
	end := closingDollars(t, 2)
	return end < 0 || isBlank(t[end+2:])
}

// mathLines looks at the display math opened by the "$$" line at p.Ix: how
// many lines it takes, up to and including the one with the closing "$$",
// and whether that line ends there (a block) or goes on with text. n is 0
// when nothing closes it before a blank line or the end of the input. It
// reads nothing.
func mathLines(p *parser.Parser) (n int, block bool) {
	start := p.Ix
	defer func() { p.Ix = start }()

	l, next, _ := peekLine(p)
	body := strings.TrimLeft(l, " \t")[2:]
	for n = 1; ; n++ {
		if end := closingDollars(body, 0); end >= 0 {
			return n, isBlank(body[end+2:])
		}
		p.Ix = next
		l, next2, ok := peekLine(p)
		if !ok || isBlank(l) {
			return 0, false
		}
		body, next = l, next2
	}
}

// mathBlock reads display math from a line starting with "$$" to the "$$"
// that closes it at the end of a line. As in a fenced block, the lines
// between are not Markdown: a line starting with '-', '+', '>' or '|' is
// part of the formula. When there is no such block it returns false having
// read nothing.
//
// Output format:
//
//	!math
//	  "TeX"
func mathBlock(p *parser.Parser) bool {
	n, block := mathLines(p)
	if !block {
		return false
	}
	start := p.Ix
	lines := make([]string, 0, n)
	for ; n > 0; n-- {
		l, next, _ := peekLine(p)
		lines = append(lines, l)
		p.Ix = next
	}
	tex := strings.TrimLeft(strings.Join(lines, "\n"), " \t")[2:]
	tex = tex[:closingDollars(tex, 0)]
	if isBlank(tex) {
		p.Ix = start
		return false
	}
	p.Emit("!math")
	p.Inc()
	p.Emit(tex)
	p.Dec()
	return true
}

// setextLevel returns '1' or '2' if l is a setext header underline (a line of
// '=' or '-'), or 0.
func setextLevel(l string) byte {
	e := expandLead(l)
	if indent(e) > 3 {
		return 0
	}
	t := strings.TrimSpace(e)
	if t == "" {
		return 0
	}
	if strings.Trim(t, "=") == "" {
		return '1'
	}
	if strings.Trim(t, "-") == "" {
		return '2'
	}
	return 0
}

// Header processes an ATX header line: '#' to '######', optionally followed
// by '!' for a title (h0) or a subtitle (more than one '#').
//
// Output format:
//
//	!h
//	  1
//	  "Header text"
//	  #headerText
//	  !type
func header(p *parser.Parser) {
	line, next, _ := peekLine(p)
	p.Ix = next

	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	rest := line[n:]
	title := false
	if strings.HasPrefix(rest, "!") {
		title = true
		rest = rest[1:]
	}

	var lv byte
	if !title {
		lv = '0' + byte(n) // h1...h6
	} else if n > 1 {
		lv = 'h' // subtitle
	} else {
		lv = '0' // title
	}

	emitHeader(p, lv, stripClosingHashes(strings.TrimSpace(rest)))
}

// stripClosingHashes removes an optional closing sequence of '#' (preceded by
// a space, or making up the whole text).
func stripClosingHashes(s string) string {
	t := strings.TrimRight(s, "#")
	if t == "" {
		return ""
	}
	if t != s && (t[len(t)-1] == ' ' || t[len(t)-1] == '\t') {
		return strings.TrimSpace(t)
	}
	return s
}

func emitHeader(p *parser.Parser, lv byte, s string) {
	var key, typ string
	typ, s = getType(s)
	key, s = getKey(s)

	p.Emit("!h")
	p.Inc()
	p.Emit(string(lv))
	p.Emit(s) // The header text
	p.Emit("#" + key)
	p.Emit("!" + typ)
	p.Dec()
}

// paragraph reads lines until a blank line or a line that starts another
// block. A line of '=' or '-' under it turns it into a (setext) header.
//
// A "$$" line starts another block only when its formula is a block of its
// own (mathBlock). Display math closed with text after it is part of the
// paragraph, all its lines; one that is not closed is text.
func paragraph(p *parser.Parser, head, pre string) {

	var lines []string
	take := 0 // lines of display math still to take as they are

	for first := true; ; first = false {
		l, next, ok := peekLine(p)
		if !ok || isBlank(l) {
			break
		}
		math := false
		if take == 0 && classify(l) == kMath {
			n, block := mathLines(p)
			if block && !first {
				break
			}
			take, math = n, true
		}
		if take > 0 {
			take--
		} else if !first && !math {
			if lv := setextLevel(l); lv != 0 && head == "!p" {
				p.Ix = next
				emitHeader(p, lv, strings.TrimSpace(strings.Join(lines, "\n")))
				return
			}
			if interrupts(l) {
				break
			}
		}
		lines = append(lines, strings.TrimLeft(l, " \t"))
		p.Ix = next
	}

	text := strings.TrimRight(strings.Join(lines, "\n"), " \t")
	if text == "" && pre == "" {
		return
	}

	lv := p.Level()
	if head != "" {
		p.Emit(head)
		p.Inc()
	}
	p.Emit(pre + text)
	p.SetLevel(lv)
}

// subBlocks parses text as a document and emits its blocks as children of a
// new node head.
func subBlocks(p *parser.Parser, head, text string) {
	eh := eventhandler.New()
	sp := parser.New([]byte(text), eh)
	for block(sp) {
	}

	base := p.Level()
	p.Emit(head)
	for i := 0; i < eh.Len(); i++ {
		s, lv := eh.Item(i)
		p.SetLevel(base + 1 + lv)
		p.Emit(s)
	}
	p.SetLevel(base)
}

// inFence reports whether lines leave a fenced code block open.
func inFence(lines []string) bool {
	open := false
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimLeft(l, " "), "```") {
			open = !open
		}
	}
	return open
}

// stripQuotes removes the '>' markers of nested block quotes from l.
func stripQuotes(l string) string {
	for {
		e := expandLead(l)
		ind := indent(e)
		if ind > 3 || ind >= len(e) || e[ind] != '>' {
			return l
		}
		l = strings.TrimPrefix(e[ind+1:], " ")
	}
}

// quote reads a block quote: consecutive lines starting with '>', plus lazy
// continuation lines of a paragraph. Its content may be any block, including
// other quotes.
func quote(p *parser.Parser) {

	var lines []string
	lazy := false

	for {
		l, next, ok := peekLine(p)
		if !ok {
			break
		}
		e := expandLead(l)
		ind := indent(e)
		if ind <= 3 && ind < len(e) && e[ind] == '>' {
			c := strings.TrimPrefix(e[ind+1:], " ")
			lines = append(lines, c)
			p.Ix = next
			lazy = classify(stripQuotes(c)) == kText && !inFence(lines)
			continue
		}
		if lazy && !interrupts(l) && !isListStart(l) {
			lines = append(lines, l)
			p.Ix = next
			continue
		}
		break
	}

	subBlocks(p, "!q", strings.Join(lines, "\n"))
}

type marker struct {
	ordered bool
	ch      byte // '-', '*', '+' or, for ordered lists, '.' or ')'
	start   int
	width   int // column where the content of the item starts
	content string
}

// listMarker parses the marker of a list item in e (tabs in the indentation
// expanded).
func listMarker(e string) (marker, bool) {
	var m marker

	ind := indent(e)
	if ind > 3 || ind >= len(e) {
		return m, false
	}
	t := e[ind:]

	n := 0
	switch t[0] {
	case '-', '*', '+':
		m.ch = t[0]
		n = 1
	default:
		for n < len(t) && n < 9 && t[n] >= '0' && t[n] <= '9' {
			n++
		}
		if n == 0 || n >= len(t) || (t[n] != '.' && t[n] != ')') {
			return m, false
		}
		m.ordered = true
		m.start, _ = strconv.Atoi(t[:n])
		m.ch = t[n]
		n++
	}

	rest := t[n:]
	if isBlank(rest) {
		m.width = ind + n + 1
		return m, true
	}
	if rest[0] != ' ' && rest[0] != '\t' {
		return m, false
	}
	sp := 0
	for sp < len(rest) && (rest[sp] == ' ' || rest[sp] == '\t') {
		sp++
	}
	if sp > 4 {
		// The content is indented code: the item starts one space after the marker
		m.width = ind + n + 1
		m.content = rest[1:]
	} else {
		m.width = ind + n + sp
		m.content = rest[sp:]
	}
	return m, true
}

// hasNestedList reports whether the lines of an item (after the first)
// contain a list.
func hasNestedList(lines []string) bool {
	for _, l := range lines[1:] {
		if indent(l) == 0 && isListStart(l) {
			return true
		}
	}
	return false
}

func isListStart(l string) bool {
	e := expandLead(l)
	if isHR(strings.TrimSpace(e)) {
		return false
	}
	_, ok := listMarker(e)
	return ok
}

// list reads a list: consecutive items with the same kind of marker. The
// lines of an item are those indented at least up to its content, plus lazy
// continuation lines; they are parsed as a document of their own.
//
// The list is loose (its paragraphs are rendered with <p>) if a blank line
// separates two items or two blocks of an item.
func list(p *parser.Parser) {

	l, _, _ := peekLine(p)
	m0, _ := listMarker(expandLead(l))

	if m0.ordered {
		p.Emit("!ol")
	} else {
		p.Emit("!ul")
	}
	base := p.Level()
	p.Inc()

	if m0.ordered && m0.start != 1 {
		p.Emit("!start")
		p.Inc()
		p.Emit(strconv.Itoa(m0.start))
		p.Dec()
	}

	loose := false

	for {
		l, next, ok := peekLine(p)
		if !ok {
			break
		}
		e := expandLead(l)
		m, ok := listMarker(e)
		if !ok || isHR(strings.TrimSpace(e)) || m.ordered != m0.ordered || m.ch != m0.ch {
			break
		}
		p.Ix = next

		lines := []string{m.content}
		blank := 0

		for {
			l, next, ok := peekLine(p)
			if !ok {
				break
			}
			if isBlank(l) {
				blank++
				p.Ix = next
				continue
			}
			e := expandLead(l)
			if indent(e) >= m.width {
				if blank > 0 {
					// A blank line between two blocks of the item makes the
					// list loose; one between the items of a nested list
					// only concerns that list.
					c := e[m.width:]
					if indent(c) == 0 && !(isListStart(c) && hasNestedList(lines)) {
						loose = true
					}
					for ; blank > 0; blank-- {
						lines = append(lines, "")
					}
				}
				lines = append(lines, e[m.width:])
				p.Ix = next
				continue
			}
			last := lines[len(lines)-1]
			if blank == 0 && last != "" && !inFence(lines) && !interrupts(l) && !isListStart(l) {
				lines = append(lines, strings.TrimLeft(l, " \t"))
				p.Ix = next
				continue
			}
			break
		}

		subBlocks(p, "!li", strings.Join(lines, "\n"))

		// A blank line before the next item makes the list loose
		if blank > 0 {
			if l, _, ok := peekLine(p); ok {
				e := expandLead(l)
				if m2, ok := listMarker(e); ok && !isHR(strings.TrimSpace(e)) && m2.ordered == m0.ordered && m2.ch == m0.ch {
					loose = true
				}
			}
		}
	}

	if loose {
		p.Emit("!loose")
	}
	p.SetLevel(base)
}
