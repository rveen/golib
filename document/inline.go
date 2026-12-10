package document

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Inline elements. Code spans, backslash escapes, images, links and raw HTML
// tags are replaced by placeholders first, so that emphasis is never looked
// for inside them (an '_' in a URL, a '*' in code). Emphasis follows the
// CommonMark rules for delimiter runs of '*' and '_'.

var (
	tagRe    = regexp.MustCompile(`^(?:</?[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?/?>|<!--[\s\S]*?-->)`)
	strikeRe = regexp.MustCompile(`~~([^~\s](?:[^~]*[^~\s])?)~~`)
	holdRe   = regexp.MustCompile("([0-9]+)")
)

type inlineState struct {
	held []string
}

// hold stores s and returns a placeholder for it. The placeholder characters
// are in the private use area: neither space nor punctuation, so they count as
// letters when classifying delimiter runs.
func (x *inlineState) hold(s string) string {
	x.held = append(x.held, s)
	return "" + strconv.Itoa(len(x.held)-1) + ""
}

func (x *inlineState) restore(s string) string {
	for i := 0; i < 4 && strings.Contains(s, ""); i++ {
		s = holdRe.ReplaceAllStringFunc(s, func(m string) string {
			n, _ := strconv.Atoi(m[len("") : len(m)-len("")])
			if n < len(x.held) {
				return x.held[n]
			}
			return m
		})
	}
	return s
}

func inLine(s string) string {
	x := &inlineState{}

	s = x.codeSpans(s)
	s = x.escapes(s)

	s = strings.ReplaceAll(s, "___?", x.hold("<input class='form-control' type='text'/>"))
	s = strings.ReplaceAll(s, "_ok_?", x.hold("<input class='btn btn-primary' type='submit' value='Submit'>"))

	s = img.ReplaceAllStringFunc(s, func(m string) string {
		return x.hold(img.ReplaceAllString(m, "<img style=\"$3\" src=\"$2\">"))
	})
	s = img2.ReplaceAllStringFunc(s, func(m string) string {
		return x.hold(img2.ReplaceAllString(m, "<img style=\"$2\" src=\"$1\">"))
	})
	s = link.ReplaceAllStringFunc(s, func(m string) string {
		g := link.FindStringSubmatch(m)
		return x.hold(anchorTag(g[2])) + g[1] + x.hold("</a>")
	})
	s = link2.ReplaceAllStringFunc(s, func(m string) string {
		g := link2.FindStringSubmatch(m)
		url, _ := linkDest(g[1])
		return x.hold(anchorTag(g[1]) + url + "</a>")
	})
	s = x.rawHTML(s)

	s = emphasis(s)
	s = strikeRe.ReplaceAllString(s, "<del>$1</del>")

	s = x.restore(s)

	s = strings.ReplaceAll(s, ">-implements</a>", "><img class='icon' src='/static/icons/bl/arrow-right.svg'><img class='icon' src='/static/icons/bl/implements.svg'></a>")
	s = strings.ReplaceAll(s, ">-tests</a>", "><img class='icon' src='/static/icons/bl/arrow-left.svg'><img class='icon' src='/static/icons/bl/tests.svg'></a>")

	return s
}

// linkDest splits what is between the parentheses of a link into the URL
// and an optional title in double or single quotes: (url "title"). The URL
// may be written in angle brackets, and may hold balanced parentheses (and,
// unlike CommonMark, spaces).
func linkDest(s string) (url, title string) {
	s = strings.TrimSpace(s)
	if n := len(s); n >= 2 && (s[n-1] == '"' || s[n-1] == '\'') {
		q := s[n-1]
		if i := strings.LastIndexByte(s[:n-1], q); i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
			title = s[i+1 : n-1]
			s = strings.TrimSpace(s[:i])
		}
	}
	if len(s) >= 2 && s[0] == '<' && s[len(s)-1] == '>' {
		s = s[1 : len(s)-1]
	}
	return s, title
}

// anchorTag returns the opening <a> tag for the destination of a link.
func anchorTag(dest string) string {
	url, title := linkDest(dest)
	tag := "<a href=\"" + strings.ReplaceAll(url, "\"", "%22") + "\""
	if title != "" {
		tag += " title=\"" + strings.ReplaceAll(title, "\"", "&quot;") + "\""
	}
	return tag + ">"
}

// codeSpans replaces `code` (any number of backticks, closed by the same
// number) by placeholders.
func (x *inlineState) codeSpans(s string) string {
	if !strings.Contains(s, "`") {
		return s
	}
	var b strings.Builder
	run := func(i int) int {
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		return j - i
	}

	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' && i+1 < len(s) && s[i+1] == '`' {
			b.WriteString("\\`") // escaped, left for escapes()
			i += 2
			continue
		}
		if c != '`' {
			b.WriteByte(c)
			i++
			continue
		}
		n := run(i)
		end := -1
		for j := i + n; j < len(s); {
			if s[j] == '`' {
				m := run(j)
				if m == n {
					end = j
					break
				}
				j += m
			} else {
				j++
			}
		}
		if end < 0 {
			b.WriteString(s[i : i+n])
			i += n
			continue
		}
		content := strings.ReplaceAll(s[i+n:end], "\n", " ")
		if len(content) >= 2 && content[0] == ' ' && content[len(content)-1] == ' ' && strings.Trim(content, " ") != "" {
			content = content[1 : len(content)-1]
		}
		b.WriteString(x.hold("<code>" + content + "</code>"))
		i = end + n
	}
	return b.String()
}

// escapes replaces a backslash followed by ASCII punctuation by that
// character, taken literally.
func (x *inlineState) escapes(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			c := s[i+1]
			switch c {
			case '<':
				b.WriteString(x.hold("&lt;"))
			case '>':
				b.WriteString(x.hold("&gt;"))
			case '&':
				b.WriteString(x.hold("&amp;"))
			case '"':
				b.WriteString(x.hold("&quot;"))
			default:
				b.WriteString(x.hold(string(c)))
			}
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isASCIIPunct(c byte) bool {
	return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", c) >= 0
}

// rawHTML replaces inline HTML tags and comments by placeholders.
func (x *inlineState) rawHTML(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			if m := tagRe.FindString(s[i:]); m != "" {
				b.WriteString(x.hold(m))
				i += len(m) - 1
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

type delimRun struct {
	ch          byte
	n, orig     int
	open, close bool
	active      bool
	pre, post   string // closing tags before, opening tags after the run
}

type inlineToken struct {
	text string
	d    *delimRun
}

func isSpaceRune(r rune) bool { return unicode.IsSpace(r) }
func isPunctRune(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }

// emphasis turns runs of '*' and '_' into <em> and <strong>, following the
// CommonMark algorithm: left- and right-flanking runs, no intraword '_', and
// the rule of 3.
func emphasis(s string) string {
	if !strings.ContainsAny(s, "*_") {
		return s
	}

	var toks []inlineToken
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c != '*' && c != '_' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == c {
			j++
		}
		if start < i {
			toks = append(toks, inlineToken{text: s[start:i]})
		}

		prev, next := ' ', ' '
		if i > 0 {
			prev, _ = utf8.DecodeLastRuneInString(s[:i])
		}
		if j < len(s) {
			next, _ = utf8.DecodeRuneInString(s[j:])
		}
		lf := !isSpaceRune(next) && (!isPunctRune(next) || isSpaceRune(prev) || isPunctRune(prev))
		rf := !isSpaceRune(prev) && (!isPunctRune(prev) || isSpaceRune(next) || isPunctRune(next))

		d := &delimRun{ch: c, n: j - i, orig: j - i, active: true}
		if c == '*' {
			d.open, d.close = lf, rf
		} else {
			d.open = lf && (!rf || isPunctRune(prev))
			d.close = rf && (!lf || isPunctRune(next))
		}
		toks = append(toks, inlineToken{d: d})
		i = j
		start = j
	}
	if start < len(s) {
		toks = append(toks, inlineToken{text: s[start:]})
	}

	for ci := range toks {
		cd := toks[ci].d
		if cd == nil || !cd.close || !cd.active {
			continue
		}
		for cd.n > 0 {
			oi := -1
			for k := ci - 1; k >= 0; k-- {
				od := toks[k].d
				if od == nil || !od.active || od.n == 0 || od.ch != cd.ch || !od.open {
					continue
				}
				if (od.close || cd.open) && (od.orig+cd.orig)%3 == 0 && !(od.orig%3 == 0 && cd.orig%3 == 0) {
					continue
				}
				oi = k
				break
			}
			if oi < 0 {
				break
			}
			od := toks[oi].d
			use, tag := 1, "em"
			if od.n >= 2 && cd.n >= 2 {
				use, tag = 2, "strong"
			}
			od.n -= use
			cd.n -= use
			od.post = "<" + tag + ">" + od.post
			cd.pre = cd.pre + "</" + tag + ">"
			for k := oi + 1; k < ci; k++ {
				if toks[k].d != nil {
					toks[k].d.active = false
				}
			}
		}
	}

	var b strings.Builder
	for _, t := range toks {
		if t.d == nil {
			b.WriteString(t.text)
			continue
		}
		b.WriteString(t.d.pre)
		b.WriteString(strings.Repeat(string(t.d.ch), t.d.n))
		b.WriteString(t.d.post)
	}
	return b.String()
}

// paraInline renders the text of a paragraph: hard line breaks (two or more
// trailing spaces, or a backslash, at the end of a line), then inline
// elements.
func paraInline(s string) string {
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines)-1; i++ {
		l := lines[i]
		bs := len(l) - len(strings.TrimRight(l, "\\"))
		switch {
		case strings.HasSuffix(l, "  "):
			lines[i] = strings.TrimRight(l, " ") + "<br />"
		case bs%2 == 1:
			lines[i] = l[:len(l)-1] + "<br />"
		default:
			lines[i] = strings.TrimRight(l, " ")
		}
	}
	return inLine(strings.Join(lines, "\n"))
}
