package document

import (
	"regexp"
	"strings"

	"github.com/rveen/golib/csv"
	"github.com/rveen/golib/parser"
)

var (
	anchor     = regexp.MustCompile(`{#\w+}`)
	typ        = regexp.MustCompile(`{!\w+}`)
	link       = regexp.MustCompile(`\[([^\]]+)\]\(((?:[^()]|\([^()]*\))+)\)`)
	link2      = regexp.MustCompile(`\[\]\(((?:[^()]|\([^()]*\))+)\)`)
	img        = regexp.MustCompile(`!\[([^\]]+)\]\( *([^ ]+) *([^\)]*)\)`)
	img2       = regexp.MustCompile(`!\[\]\( *([^ ]+) *(.*)\)`)
	toonHeader = regexp.MustCompile(`^([\w_-]+)\[(\d*)\]\{([^}]+)\}:\s*$`)
)

// Markdown entities:
//
// Block:
// - !p, text: paragraph / block quote
// - !pre_xxx: code
// - !h, header
// - !tb, table
// - !ul, !ol, list (numbered or not)
// - !dl, definition list
// - input, form (->action->output)
// - !g, data
// - !x command
//
// Inline:
// - image
// - link
// - style
//

func getKey(s string) (string, string) {
	ii := anchor.FindStringIndex(s)
	key := ""

	if ii != nil {
		key = s[ii[0]+2 : ii[1]-1]
		s = s[:ii[0]]
	} else {
		key = Normalize(s)
	}
	return key, strings.TrimSpace(s)
}

func getType(s string) (string, string) {
	ii := typ.FindStringIndex(s)
	key := ""

	if ii == nil {
		return "", s
	}

	key = s[ii[0]+2 : ii[1]-1]
	s = s[:ii[0]]

	return key, strings.TrimSpace(s)
}

func definition(p *parser.Parser) {
	p.Byte() // Consume '>'
	paragraph(p, "!qd", "")
}

func command(p *parser.Parser) {
	s := p.Line()

	if s == ".csv" {
		tableCsv(p, "")
		return
	}

	if strings.HasPrefix(s, ".csv ") {
		ss := strings.Fields(s)
		if len(ss) > 1 {
			tableCsv(p, ss[1])
		} else {
			tableCsv(p, "")
		}
		return
	}

	// .var EXPR evaluated EXPR with the whole template context of the
	// request, also for Markdown that is not a template (files in
	// repositories), so a document's author could call any context function
	// ($sql among them). Disabled: a .var line is now plain text.
	//
	// if strings.HasPrefix(s, ".var ") {
	// 	v := strings.TrimSpace(s[4:])
	// 	p.Emit("!var")
	// 	p.Inc()
	// 	p.Emit(v)
	// 	p.Dec()
	// 	return
	// }

	if s == ".bp" || s == ".page" {
		p.Emit("<div class='pagebreak'></div>")
		return
	}

	p.Emit(s)
}

// CSV Table
//
// - If ||, first column is key
// - If separation line is present, first row is key
func tableCsv(p *parser.Parser, hmode string) {

	header := true

	p.Emit("!tb")
	p.Inc()

	for {
		line := strings.TrimSpace(p.Line())

		if line == "" {
			break
		}

		if line[0] == '#' {
			continue
		}

		ss := csv.Split(line)

		// Header

		if header {

			p.Emit("!tr")
			p.Inc()
			for _, s := range ss {
				k, v := getKey(s)
				p.Emit(v)
				p.Inc()
				p.Emit(k)
				p.Dec()
				// p.Emit(strings.TrimSpace(s))
			}
			p.Dec()
			header = false
			continue
		}

		// Data line

		p.Emit("!tr")
		p.Inc()
		for _, s := range ss {
			p.Emit(strings.TrimSpace(s))
		}
		p.Dec()
	}

	switch hmode {
	case "hrow", "", "h":
		p.Emit("!hrow")
	case "hcol", "v":
		p.Emit("!hcol")
	case "hboth", "hv":
		p.Emit("!hrow")
		p.Emit("!hcol")
	}

	p.Dec()
}

// Table
//
// - If ||, first column is key
// - If separation line is present, first row is key
func table(p *parser.Parser) {

	p.Emit("!tb")
	p.Inc()

	tableV := false
	tableH := false
	doNotNormalize := false

	var header []string

	emitHeader := func() {
		p.Emit("!tr")
		p.Inc()
		for _, f := range header {
			if tableV || tableH {
				k, s := getKey(f)
				p.Emit(s)
				p.Inc()
				p.Emit(k)
				p.Dec()
			} else {
				p.Emit(f)
			}
		}
		p.Dec()
	}

	row := 0

	for {
		if p.PeekByte() != '|' {
			break
		}
		p.Byte()
		s := p.Line()
		if len(s) < 3 {
			continue
		}

		if s[0] == '|' {
			tableV = true
			s = s[1:]
		}
		if s[0] == ' ' {
			s = s[1:]
		}
		if strings.HasPrefix(s, "---") || strings.HasPrefix(s, ":---") || (row == 1 && isSeparatorRow(s)) {
			tableH = true
			continue
		}

		s = strings.TrimSpace(s)

		// Clean the last | because of the split
		if len(s) > 0 && s[len(s)-1] == '|' && !strings.HasSuffix(s, "\\|") {
			s = s[:len(s)-1]
		}

		ff := splitCells(s)
		for i, f := range ff {
			ff[i] = strings.TrimSpace(f)
		}

		switch row {
		case 0:
			header = ff
		case 1:
			emitHeader()
			fallthrough
		default:
			p.Emit("!tr")
			p.Inc()
			for i, f := range ff {
				if i == 0 && tableV {
					if f == "" {
						f = "_"
					} else if f[0] == '_' {
						doNotNormalize = true
						f = f[1:]
					}

					// TODO do not emit key if == text: adapt data.go
					if doNotNormalize {
						p.Emit(f)
						p.Inc()
						p.Emit(f)
						p.Dec()
					} else {
						k, s := getKey(f)
						p.Emit(s)
						p.Inc()
						p.Emit(k)
						p.Dec()
					}
				} else {
					p.Emit(f)
				}
			}
			p.Dec()
		}

		row++
	}
	// A table with a header and no body rows
	if row == 1 {
		emitHeader()
	}
	if tableV {
		p.Emit("!hcol")
	}
	if tableH {
		p.Emit("!hrow")
	}
	p.Dec()
}

// splitCells splits a table row at its '|'s, but not at one inside math
// ($|x|$) or escaped with a backslash (\|, which the cell shows as '|').
func splitCells(s string) []string {
	var cells []string
	from := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 < len(s) && isASCIIPunct(s[i+1]) {
				i++
			}
		case '$':
			if _, _, end := mathAt(s, i); end > 0 {
				i = end - 1
			} else if strings.HasPrefix(s[i:], "$$") {
				i++
			}
		case '|':
			cells = append(cells, s[from:i])
			from = i + 1
		}
	}
	return append(cells, s[from:])
}

// isSeparatorRow reports whether s (a table line without its leading '|') is
// a GFM delimiter row: cells of '-' with optional ':' at either end, such as
// "|:--|--:|" or "| :-: | --- |".
func isSeparatorRow(s string) bool {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "|")
	n := 0
	for _, c := range strings.Split(s, "|") {
		c = strings.TrimSpace(c)
		c = strings.TrimPrefix(c, ":")
		c = strings.TrimSuffix(c, ":")
		if c == "" || strings.Trim(c, "-") != "" {
			return false
		}
		n++
	}
	return n > 0
}

// ttable detects and parses a TOON table (https://toonformat.dev).
//
// Header line format: title[N]{field1 | field2 | ...}:
// Followed by indented data rows with the same separator.
//
// Returns true if a TOON table was parsed; else returns false.
func ttable(p *parser.Parser) bool {

	i := p.Ix
	line := p.Line()

	l := line
	if len(l) > 30 {
		l = l[0:30]
	}

	m := toonHeader.FindStringSubmatch(line)
	if m == nil {
		p.Ix = i // Unread line
		return false
	}

	title := m[1]
	fields := m[3]

	// Detect separator: prefer '|', fall back to ','
	sep := ","
	if strings.ContainsRune(fields, '|') {
		sep = "|"
	}

	names := splitAndTrim(fields, sep)

	p.Emit("!tb")
	p.Inc()
	p.Emit("!title")
	p.Inc()
	p.Emit(title)
	p.Dec()

	// Header row
	p.Emit("!tr")
	p.Inc()
	for _, name := range names {
		p.Emit(name)
	}
	p.Dec()

	// Data rows — consume while next line is indented
	for {
		c := p.PeekByte()
		if c != ' ' && c != '\t' {
			break
		}
		row := strings.TrimSpace(p.Line())
		if row == "" {
			break
		}
		cells := splitAndTrim(row, sep)
		p.Emit("!tr")
		p.Inc()
		for _, cell := range cells {
			p.Emit(cell)
		}
		p.Dec()
	}

	p.Emit("!hrow")
	p.Dec()
	return true
}

// splitAndTrim splits s by sep and trims whitespace and optional surrounding
// quotes (" or ') from each field.
func splitAndTrim(s, sep string) []string {
	parts := strings.Split(s, sep)
	for i, f := range parts {
		f = strings.TrimSpace(f)
		if len(f) >= 2 {
			if (f[0] == '"' && f[len(f)-1] == '"') ||
				(f[0] == '\'' && f[len(f)-1] == '\'') {
				f = f[1 : len(f)-1]
			}
		}
		parts[i] = f
	}
	return parts
}

// Code processes ```[lang] entries
// Read all lines until a line that starts with '`'
func code(p *parser.Parser) {

	s := p.Line()
	// Any syntax specified?
	for {
		if s != "" && s[0] == '`' {
			s = s[1:]
		} else {
			break
		}
	}
	s = strings.TrimSpace(s)
	if s == "" {
		s = "code"
	}

	p.Emit("!pre")
	p.Inc()
	p.Emit(s)

	for {
		if p.End() {
			break
		}
		s = p.Line()
		if strings.HasPrefix(s, "```") {
			break
		}
		p.Emit(s)

		if p.End() {
			break
		}
	}
	p.Dec()
}

// Data reads all lines as OGDL until } is found
func data(p *parser.Parser) {

	// discard first line
	p.Line()

	p.Emit("!g")
	p.Inc()

	var sb strings.Builder

	for {
		s := p.Line()
		sb.WriteString(s)

		if p.PeekByte() == '}' || p.End() {
			p.Line()
			break
		}
	}

	p.Emit(sb.String())
	p.Dec()
}
