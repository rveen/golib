// A markdown processor. Converts markdown to an internal format that may be
// rendered later as HTML or treated as data
//
// The markdown does follow mostly the de-facto rules, but not all.
package document

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rveen/golib/eventhandler"
	"github.com/rveen/golib/parser"
	"github.com/rveen/ogdl/v2"
)

type Document struct {
	stream  *eventhandler.EventHandler
	g       *ogdl.Node
	parts   *ogdl.Node
	ix      int
	Context *ogdl.Node // Context to solver variables
}

// New parses a markdown+ text string and returnes a Document object.
func New(s string) (*Document, error) {

	doc := &Document{}

	doc.stream = eventhandler.New()
	p := parser.New([]byte(s), doc.stream)

	for block(p) {
	}

	doc.g = doc.stream.Graph()

	return doc, nil
}

type headers struct {
	h  []string
	ix []int // used for numbering the headers
	n  int
}

// HtmlNested returnes the Document in HTML format, with header anchors
// containing the full path (from upper headers)
func (doc *Document) HtmlNested() string {
	return doc.html(false)
}

// Html returnes the Document in HTML format
func (doc *Document) Html() string {
	return doc.html(true)
}

func (doc *Document) html(flat bool) string {

	var sb strings.Builder

	if doc == nil || doc.g == nil {
		return ""
	}

	hh := &headers{}
	if flat {
		hh = nil
	}

	numbered := false

	for _, n := range doc.g.Out {

		s := n.ThisString()

		switch s {
		case "!h":
			if isNumbered(n.GetAt(1).ThisString()) {
				numbered = true
				n.Out[1].Data = n.GetAt(1).ThisString()[3:]
			}
			headerToHtml(n, &sb, hh, "", numbered)
		default:
			if !doc.blockToHtml(n, &sb) {
				sb.WriteString(s)
			}
		}
	}

	return sb.String()
}

func variable(v string, ctx *ogdl.Node) string {

	if ctx == nil {
		return ""
	}

	r, _ := ctx.EvalString(v)
	return _string(r)
}

func _string(i interface{}) string {
	if i == nil {
		return ""
	}
	if v, ok := i.([]byte); ok {
		return string(v)
	}
	if v, ok := i.(string); ok {
		return v
	}
	if v, ok := i.(*ogdl.Node); ok {
		return v.String()
	}
	return fmt.Sprint(i)
}

// Html returnes the Document in HTML format
func (doc *Document) HtmlWithLinks(urlbase string) string {

	var sb strings.Builder

	if doc.g == nil {
		return ""
	}

	hh := &headers{}
	numbered := false

	for _, n := range doc.g.Out {

		s := n.ThisString()

		switch s {
		case "!h":
			if isNumbered(n.GetAt(1).ThisString()) {
				numbered = true
				n.Out[1].Data = n.GetAt(1).ThisString()[3:]
			}
			headerToHtml(n, &sb, hh, urlbase, numbered)
		default:
			doc.blockToHtml(n, &sb)
		}
	}

	return sb.String()
}

// TODO: Re-visit numbering
func isNumbered(text string) bool {
	// return strings.HasPrefix(text, "1. ")
	return false
}

// Html returnes the Document in HTML format, but skip the first header
func (doc *Document) HtmlNoHeader() string {

	var sb strings.Builder
	header := false

	for _, n := range doc.g.Out {

		s := n.ThisString()

		switch s {
		case "!h":
			if header {
				headerToHtml(n, &sb, nil, "", false)
			}
			header = true
		default:
			doc.blockToHtml(n, &sb)
		}
	}

	return sb.String()
}

// HasPart reports whether the document has the part indicated by the given
// path, that is, whether Part(path) finds a section rather than returning an
// empty document.
func (doc *Document) HasPart(path string) bool {
	part := doc.partNode(path)
	return part != nil && part.Len() != 0
}

// Part returns the part of the document indicated by the given path, or an
// empty document if there is no such part (see HasPart).
func (doc *Document) Part(path string) *Document {

	part := doc.partNode(path)
	if part == nil || part.Len() == 0 {
		return &Document{}
	}
	return doc.partFrom(part)
}

// partNode returns the entry of the given path in the index of parts,
// building that index on first use.
func (doc *Document) partNode(path string) *ogdl.Node {

	// This assumes that the Doc is a constant (generated once)
	if doc.parts == nil {

		eh := eventhandler.New()

		for i, n := range doc.g.Out {
			s := n.ThisString()

			switch s {
			case "!h":
				headerToPart(n, eh, i)
			}
		}
		doc.parts = eh.Graph()
	}

	return doc.parts.Lookup(path)
}

func (doc *Document) partFrom(part *ogdl.Node) *Document {

	start := int(part.Lookup("_start").Int64())
	level := int(part.Lookup("_level").Int64())
	end := doc.g.Len()

	// End is next header with same 'level'
	for i := start + 1; i < doc.g.Len(); i++ {

		n := doc.g.Out[i]
		if n.ThisString() != "!h" {
			continue
		}
		lv, _ := strconv.Atoi(n.GetAt(0).ThisString())
		if lv <= level {
			end = i
			break
		}
	}

	g := ogdl.New(nil)
	g.Out = doc.g.Out[start:end]

	return &Document{g: g}
}

// Data returns the Document as OGDL data
func (doc *Document) Data() *ogdl.Node {

	eh := eventhandler.New()
	doc.ix = 0

	for {
		s, n := doc.stream.Item(doc.ix)

		if n < 0 {
			break
		}

		doc.ix++

		// Only top-level blocks: not headers or tables inside quotes or lists
		if n != 0 {
			continue
		}

		switch s {
		case "!h":
			doc.headerToData(eh)
		case "!p":
			// doc.textToData(eh)
		case "!tb":
			doc.tableToData(eh)
		}
	}

	return eh.Graph()
}

// Structure returns (only) the headers as OGDL data
func (doc *Document) Structure() *ogdl.Node {

	eh := eventhandler.New()
	doc.ix = 0

	for {
		s, n := doc.stream.Item(doc.ix)

		if n < 0 {
			break
		}

		doc.ix++

		// Only top-level blocks: not headers or tables inside quotes or lists
		if n != 0 {
			continue
		}

		switch s {
		case "!h":
			doc.headerToData(eh)
		}
	}

	return eh.Graph()
}

// Compare the structure of two documents.
// All headers of ref need to be in doc. Order is not important, but nesting is.
func (doc *Document) CompareStructure(ref *Document) (bool, string) {

	d := doc.Structure()
	dr := ref.Structure()

	return _compare(d, dr, "")
}

func _compare(d, dr *ogdl.Node, s string) (bool, string) {

	r := true
	// Check that at this level all headers in dr are in d
	for _, h := range dr.Out {
		hs := h.ThisString()
		hr := d.Lookup(hs)
		if hr == nil {
			s += hs + " not found\n"
			r = false
		} else {
			r, s = _compare(hr, h, s)
		}
	}

	return r, s
}

func (doc *Document) Raw() *ogdl.Node {
	return doc.g
}

// Return the first paragraph of this document
func (doc *Document) Para1() string {

	for _, n := range doc.g.Out {

		s := n.ThisString()
		if s == "!p" {
			return n.String()
		}
	}

	return ""
}
