package document

import (
	"log"
	"strconv"
	"strings"

	"github.com/rveen/ogdl/v2"
)

// level
// text
// key
/*
func (doc *Document) headerToHtml(sb *strings.Builder) {

	h, _ := doc.stream.Item(doc.ix)
	doc.ix++
	text, _ := doc.stream.Item(doc.ix)
	doc.ix++
	k, _ := doc.stream.Item(doc.ix)
	doc.ix++

	text = inLine(text)

	// TODO What is faster? many sb.WriteString's, Sprintf or this:
	sb.WriteString("<h" + h + " id=\"" + k + "\">" + text + "</h" + h + ">\n")
}*/

func headerToHtml(n *ogdl.Node, sb *strings.Builder, hh *headers, urlbase string, numbered bool) {

	if n.Len() < 2 {
		return
	}

	h := n.GetAt(0).ThisString()
	text := n.GetAt(1).ThisString()
	text = inLine(text)

	// If title, no links, no anchors
	if h == "0" {
		sb.WriteString("<div class='title'>" + text + "</div>\n")
		return
	}

	// If subtitle
	if h == "h" {
		sb.WriteString("<div class='subtitle'>" + text + "</div>\n")
		return
	}

	if n.Len() == 2 {
		// TODO What is faster? many sb.WriteString's, Sprintf or this:
		sb.WriteString("<h" + h + "\">" + text + "</h" + h + ">\n")
		return
	}

	// If hh exists, keep header hierarchy. It is used to create the href
	// link to this part of the doc.
	// We do that before creating the html content so that we can include a HREF.
	key := ""
	typ := ""
	for i := 2; i < n.Len(); i++ {
		s := n.GetAt(i).ThisString()
		if strings.HasPrefix(s, "#") {
			key = s[1:]
		} else if strings.HasPrefix(s, "!") {
			typ = s[1:]
			break
		}
	}

	if typ != "" {
		typ = " data-type=\"" + typ + "\" "
	}

	if hh != nil {

		level, _ := strconv.Atoi(h)
		level -= 1

		if level > 9 {
			return
		}
		if len(hh.h) == 0 {
			hh.h = make([]string, 10)
			hh.ix = make([]int, 10)
		}

		hh.n = level
		hh.h[level] = key
		hh.ix[level] += 1

		key = ""
		number := ""
		for i := 0; i <= level; i++ {
			key += hh.h[i] + "/"
			number += strconv.Itoa(hh.ix[i]) + "."
		}

		if numbered {
			text = number + " " + text
		}

	}

	if urlbase == "" {
		sb.WriteString("<h" + h + typ + " id=\"" + key + "\">" + text + "</h" + h + ">\n")
	} else {
		sb.WriteString("<h" + h + typ + " id=\"" + key + "\"><a href='" + urlbase + "/" + key + "'>" + text + "</a></h" + h + ">\n")
	}
}

func (doc *Document) listToHtml(sb *strings.Builder, level int) {

	sb.WriteString("<ul>\n")
	for {

		// !li
		// Stop reading elements if n is 0 or -1
		_, n := doc.stream.Item(doc.ix)
		if n < 1 {
			break
		}
		doc.ix++

		// !li is followed by 3 elements: level, text, key

		// level of item
		// if the level is higher than the current one, a new list needs to
		// be included.
		s, m := doc.stream.Item(doc.ix)
		m, _ = strconv.Atoi(s)

		if m > level {
			doc.ix--
			sb.WriteString("<li>\n")
			doc.listToHtml(sb, m)
			sb.WriteString("</li>\n")
			continue
		} else if m < level {
			doc.ix--
			sb.WriteString("</ul>\n")
			return
		}

		// text of item
		doc.ix++
		text, _ := doc.stream.Item(doc.ix)
		text = inLine(text)
		doc.ix++
		//key is not used
		doc.ix++

		sb.WriteString("<li>" + text + "</li>\n")
	}

	sb.WriteString("</ul>\n")
}

func (doc *Document) tableToHtml(sb *strings.Builder) {

	hcol := false
	hrow := false

	// What type of table is it
	for i := doc.ix; i < doc.stream.Len(); i++ {
		s, n := doc.stream.Item(i)
		if n < 1 {
			break
		}
		if s == "!hrow" {
			hrow = true
		} else if s == "!hcol" {
			hcol = true
		}
	}

	if hcol && hrow {
		sb.WriteString("<table class='hboth'>\n")
	} else if hcol {
		sb.WriteString("<table class='hcol'>\n")
	} else if hrow {
		sb.WriteString("<table class='hrow'>\n")
	} else {
		sb.WriteString("<table>\n")
	}

	// Go through the rows. If hrow is true, first row is header
	row := 0
	for {
		text, n := doc.stream.Item(doc.ix)
		if n < 1 {
			break
		}
		doc.ix++

		// Each tr has rows at level 2
		if text != "!tr" {
			continue
		}

		log.Printf("hrow %v, row %d\n", hrow, row)

		if hrow && row == 0 {
			sb.WriteString("<thead>\n")
		}

		sb.WriteString("<tr>\n")

		col := 0
		for {
			text, n = doc.stream.Item(doc.ix)
			if n < 2 {
				break
			}
			doc.ix++
			if n > 2 {
				continue
			}
			if (hrow && row == 0) || (hcol && col == 0) {
				sb.WriteString("<th>")
				sb.WriteString(inLine(text))
				sb.WriteString("</th>")
			} else {
				sb.WriteString("<td>")
				sb.WriteString(inLine(text))
				sb.WriteString("</td>")
			}
			col++
		}

		sb.WriteString("</tr>\n")

		if hrow && row == 0 {
			sb.WriteString("</thead>\n")
		}

		row++
	}

	sb.WriteString("</table>\n")
}

func tableToHtml(n *ogdl.Node, sb *strings.Builder) {

	hcol := false
	hrow := false

	// What type of table is it
	for _, g := range n.Out {
		s := g.ThisString()
		if s == "!hrow" {
			hrow = true
		} else if s == "!hcol" {
			hcol = true
		}
	}

	if hcol && hrow {
		sb.WriteString("<table class='hboth'>\n")
	} else if hcol {
		sb.WriteString("<table class='hcol'>\n")
	} else if hrow {
		sb.WriteString("<table class='hrow'>\n")
	} else {
		sb.WriteString("<table>\n")
	}

	// Go through the rows. If hrow is true, first row is header
	row := 0
	for _, g := range n.Out {
		text := g.ThisString()

		// Each tr has rows at level 2
		if text != "!tr" {
			continue
		}

		if hrow && row == 0 {
			sb.WriteString("<thead>\n")
		}

		sb.WriteString("<tr>\n")

		col := 0
		for _, r := range g.Out {
			text := r.ThisString()

			if (hrow && row == 0) || (hcol && col == 0) {
				sb.WriteString("<th>")
				sb.WriteString(inLine(text))
				sb.WriteString("</th>")
			} else {
				sb.WriteString("<td>")
				sb.WriteString(inLine(text))
				sb.WriteString("</td>")
			}
			col++
		}

		sb.WriteString("</tr>\n")

		if hrow && row == 0 {
			sb.WriteString("</thead>\n")
		}

		row++
	}

	sb.WriteString("</table>\n")
}

func (doc *Document) textToHtml(sb *strings.Builder) {

	sb.WriteString("<p>")
	for {
		t, n := doc.stream.Item(doc.ix)
		if n < 1 {
			break
		}
		doc.ix++

		sb.WriteString(inLine(t))
	}

	sb.WriteString("</p>\n")
}

func codeToHtml(n *ogdl.Node, sb *strings.Builder) {

	// First node is class

	for n, g := range n.Out {
		if n == 0 {
			sb.WriteString("<pre class='")
			sb.WriteString(g.ThisString())
			sb.WriteString("'>\n")
			continue
		}
		sb.WriteString(g.ThisString())
		sb.WriteByte('\n')
	}
	sb.WriteString("</pre>\n")
}

func (doc *Document) codeToHtml(sb *strings.Builder) {

	doc.ix++

	s, _ := doc.stream.Item(doc.ix)
	log.Println("codeToHtml", s)

	sb.WriteString("<pre>")
	for {
		t, n := doc.stream.Item(doc.ix)
		if n < 1 {
			break
		}
		doc.ix++

		sb.WriteString(t)
		sb.WriteByte('\n')
	}

	sb.WriteString("</pre>\n")
}

// blockToHtml renders the blocks that are not headers. It returns false for
// nodes it does not know.
func (doc *Document) blockToHtml(n *ogdl.Node, sb *strings.Builder) bool {
	switch n.ThisString() {
	case "!pre":
		codeToHtml(n, sb)
	case "!p":
		sb.WriteString("<p>" + paraInline(nodeText(n)) + "</p>\n")
	case "!qd":
		sb.WriteString("<p class='definition'>" + paraInline(nodeText(n)) + "</p>\n")
	case "!q":
		sb.WriteString("<blockquote>\n")
		doc.blocksToHtml(n.Out, sb, false)
		sb.WriteString("</blockquote>\n")
	case "!ul", "!ol":
		doc.listNodeToHtml(n, sb)
	case "!tb":
		tableToHtml(n, sb)
	case "!hr":
		sb.WriteString("<hr>\n")
	case "!math":
		sb.WriteString("<div class=\"math display\">\\[" + mathEscaper.Replace(nodeText(n)) + "\\]</div>\n")
	// !var is disabled (see .var in markdown.go): a document built by hand
	// with a !var node shows nothing for it.
	// case "!var":
	// 	sb.WriteString(variable(n.String(), doc.Context))
	case "!g":
		// An OGDL data block is data, not content: nothing to show
	default:
		return false
	}
	return true
}

// blocksToHtml renders the content of a container (block quote, list item).
// In a tight list item, paragraphs are rendered without <p>.
func (doc *Document) blocksToHtml(nodes []*ogdl.Node, sb *strings.Builder, tight bool) {
	for i, n := range nodes {
		s := n.ThisString()
		switch {
		case tight && s == "!p":
			sb.WriteString(paraInline(nodeText(n)))
			if i < len(nodes)-1 {
				sb.WriteByte('\n')
			}
		case s == "!h":
			headerToHtml(n, sb, nil, "", false)
		default:
			if !doc.blockToHtml(n, sb) {
				sb.WriteString(s)
			}
		}
	}
}

// nodeText returns the text of a paragraph node.
func nodeText(n *ogdl.Node) string {
	var sb strings.Builder
	for _, g := range n.Out {
		sb.WriteString(g.ThisString())
	}
	return sb.String()
}

func (doc *Document) listNodeToHtml(n *ogdl.Node, sb *strings.Builder) {

	tag := "ul"
	if n.ThisString() == "!ol" {
		tag = "ol"
	}
	start := ""
	loose := false
	for _, c := range n.Out {
		switch c.ThisString() {
		case "!start":
			start = c.GetAt(0).ThisString()
		case "!loose":
			loose = true
		}
	}

	if start != "" {
		sb.WriteString("<" + tag + " start=\"" + start + "\">\n")
	} else {
		sb.WriteString("<" + tag + ">\n")
	}

	for _, li := range n.Out {
		if li.ThisString() != "!li" {
			continue
		}
		content := li.Out

		// Task lists: [ ], [x], [/] at the start of the first paragraph
		ballot := ""
		if len(content) > 0 && content[0].ThisString() == "!p" {
			text := nodeText(content[0])
			if len(text) >= 3 && text[0] == '[' && text[2] == ']' {
				switch text[1] {
				case 'x':
					ballot = "<span class='ballot-no'>☒</span>"
				case ' ':
					ballot = "<span class='ballot-empty'>☐</span>"
				case '/':
					ballot = "<span class='ballot-yes'>☑</span>"
				}
			}
			if ballot != "" {
				p := ogdl.New("!p")
				p.Add(text[3:])
				content = append([]*ogdl.Node{p}, content[1:]...)
			}
		}

		if ballot != "" {
			sb.WriteString("<li class='tasklist'>" + ballot)
		} else {
			sb.WriteString("<li>")
		}
		if loose {
			sb.WriteByte('\n')
		}
		doc.blocksToHtml(content, sb, !loose)
		sb.WriteString("</li>\n")
	}

	sb.WriteString("</" + tag + ">\n")
}
