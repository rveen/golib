package document

import (
	"strings"
	"testing"
)

// Rendering of the parts of the syntax that follow CommonMark: headers,
// thematic breaks, paragraphs, emphasis, lists and block quotes.
func TestCommonMark(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		// Headers
		{"atx", "## Two", `<h2 id="two">Two</h2>`},
		{"atx closing", "## Two ##", `<h2 id="two">Two</h2>`},
		{"atx hash in text", "## C# ##", `<h2 id="c">C#</h2>`},
		{"atx no space", "#tag", `<p>#tag</p>`},
		{"atx seven", "####### x", `<p>####### x</p>`},
		{"atx indented", "  # x", `<h1 id="x">x</h1>`},
		{"setext 1", "Title\n=====", `<h1 id="title">Title</h1>`},
		{"setext 2", "Sub\n---", `<h2 id="sub">Sub</h2>`},
		{"setext attr", "Sub {#k}\n---", `<h2 id="k">Sub</h2>`},
		{"attr", "## A {#myid} {!req}", `<h2 data-type="req"  id="myid">A</h2>`},
		{"title", "#! The title", `<div class='title'>The title</div>`},
		{"subtitle", "##! Sub", `<div class='subtitle'>Sub</div>`},

		// Thematic breaks and --
		{"hr dash", "---", `<hr>`},
		{"hr star", "* * *", `<hr>`},
		{"hr underscore", "___", `<hr>`},
		{"double dash", "-- text\n--x", "<p>-- text\n--x</p>"},
		{"hr after blank", "a\n\n---\nb", "<p>a</p>\n<hr>\n<p>b</p>"},

		// Paragraphs
		{"continuation", "one\n.two\n:three\n`four`\n![i](x.png)", "<p>one\n.two\n:three\n<code>four</code>\n<img style=\"\" src=\"x.png\"></p>"},
		{"leading space", "one\n    two", "<p>one\ntwo</p>"},
		{"interrupted by header", "a\n# h", "<p>a</p>\n<h1 id=\"h\">h</h1>"},
		{"interrupted by list", "a\n- b", "<p>a</p>\n<ul>\n<li>b</li>\n</ul>"},
		{"not interrupted by 2.", "a\n2. b", "<p>a\n2. b</p>"},
		{"hard break spaces", "a  \nb", "<p>a<br />\nb</p>"},
		{"hard break backslash", "a\\\nb", "<p>a<br />\nb</p>"},
		{"escapes", `\*a\* \<b> \_c\_`, `<p>*a* &lt;b> _c_</p>`},

		// Emphasis
		{"em", "*a* _b_", "<p><em>a</em> <em>b</em></p>"},
		{"strong", "**a** __b__", "<p><strong>a</strong> <strong>b</strong></p>"},
		{"both", "***a***", "<p><em><strong>a</strong></em></p>"},
		{"nested", "*a **b** c*", "<p><em>a <strong>b</strong> c</em></p>"},
		{"intraword _", "snake_case_name", "<p>snake_case_name</p>"},
		{"intraword *", "a*b*c", "<p>a<em>b</em>c</p>"},
		{"spaces", "2 * 3 * 4", "<p>2 * 3 * 4</p>"},
		{"unbalanced", "**a*", "<p>*<em>a</em></p>"},
		{"rule of 3", "*a**b**c*", "<p><em>a<strong>b</strong>c</em></p>"},
		{"strike", "~~a~~", "<p><del>a</del></p>"},
		{"code protects", "`*a*`", "<p><code>*a*</code></p>"},
		{"double backticks", "`` a`b ``", "<p><code>a`b</code></p>"},
		{"url protects", "[a_b](/x_y_z)", `<p><a href="/x_y_z">a_b</a></p>`},
		{"link text", "[*a*](/x)", `<p><a href="/x"><em>a</em></a></p>`},
		{"html protects", `<span class="a_b">x</span>_`, `<p><span class="a_b">x</span>_</p>`},
		{"form fields", "___? _ok_?", "<p><input class='form-control' type='text'/> <input class='btn btn-primary' type='submit' value='Submit'></p>"},

		// Lists
		{"bullets", "- a\n- b", "<ul>\n<li>a</li>\n<li>b</li>\n</ul>"},
		{"star", "* a", "<ul>\n<li>a</li>\n</ul>"},
		{"plus", "+ a", "<ul>\n<li>a</li>\n</ul>"},
		{"marker change", "- a\n* b", "<ul>\n<li>a</li>\n</ul>\n<ul>\n<li>b</li>\n</ul>"},
		{"no space", "-a", "<p>-a</p>"},
		{"ordered", "1. a\n2. b", "<ol>\n<li>a</li>\n<li>b</li>\n</ol>"},
		{"ordered paren", "1) a", "<ol>\n<li>a</li>\n</ol>"},
		{"ordered start", "7. a", "<ol start=\"7\">\n<li>a</li>\n</ol>"},
		{"nested", "- a\n  - b\n- c", "<ul>\n<li>a\n<ul>\n<li>b</li>\n</ul>\n</li>\n<li>c</li>\n</ul>"},
		{"mixed", "1. a\n   - b", "<ol>\n<li>a\n<ul>\n<li>b</li>\n</ul>\n</li>\n</ol>"},
		{"loose", "- a\n\n- b", "<ul>\n<li>\n<p>a</p>\n</li>\n<li>\n<p>b</p>\n</li>\n</ul>"},
		{"two paragraphs", "- a\n\n  b", "<ul>\n<li>\n<p>a</p>\n<p>b</p>\n</li>\n</ul>"},
		{"inner loose only", "- a\n  - b\n\n  - c", "<ul>\n<li>a\n<ul>\n<li>\n<p>b</p>\n</li>\n<li>\n<p>c</p>\n</li>\n</ul>\n</li>\n</ul>"},
		{"lazy", "- a\nb", "<ul>\n<li>a\nb</li>\n</ul>"},
		{"code in item", "- a\n  ```\n  x\n  ```", "<ul>\n<li>a\n<pre class='code'>\nx\n</pre>\n</li>\n</ul>"},
		{"task", "- [ ] a", "<ul>\n<li class='tasklist'><span class='ballot-empty'>☐</span> a</li>\n</ul>"},

		// Block quotes
		{"quote", "> a\n> b", "<blockquote>\n<p>a\nb</p>\n</blockquote>"},
		{"quote paragraphs", "> a\n>\n> b", "<blockquote>\n<p>a</p>\n<p>b</p>\n</blockquote>"},
		{"quote lazy", "> a\nb", "<blockquote>\n<p>a\nb</p>\n</blockquote>"},
		{"quote nested", "> a\n>> b", "<blockquote>\n<p>a</p>\n<blockquote>\n<p>b</p>\n</blockquote>\n</blockquote>"},
		{"quote blocks", "> # h\n> - x", "<blockquote>\n<h1 id=\"h\">h</h1>\n<ul>\n<li>x</li>\n</ul>\n</blockquote>"},
		{"quote ends", "> a\n\nb", "<blockquote>\n<p>a</p>\n</blockquote>\n<p>b</p>"},
	} {
		d, _ := New(c.in)
		if got := strings.TrimSpace(d.Html()); got != c.want {
			t.Errorf("%s: %q\n got: %q\nwant: %q", c.name, c.in, got, c.want)
		}
	}
}

// Bugs T1, T2, L3 and X3 of gserver's webapp/markdown.md.
func TestBugs(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"T1 alignment row", "| a | b |\n|:--|--:|\n| 1 | 2 |", "<table class='hrow'>\n<thead>\n<tr>\n<th>a</th><th>b</th></tr>\n</thead>\n<tr>\n<td>1</td><td>2</td></tr>\n</table>"},
		{"T1 centered", "| a |\n| :-: |\n| 1 |", "<table class='hrow'>\n<thead>\n<tr>\n<th>a</th></tr>\n</thead>\n<tr>\n<td>1</td></tr>\n</table>"},
		{"T1 dash data row", "| a | b |\n| 1 | 2 |\n| - | - |", "<table>\n<tr>\n<td>a</td><td>b</td></tr>\n<tr>\n<td>1</td><td>2</td></tr>\n<tr>\n<td>-</td><td>-</td></tr>\n</table>"},
		{"T2 header only", "| a | b |\n|---|---|", "<table class='hrow'>\n<thead>\n<tr>\n<th>a</th><th>b</th></tr>\n</thead>\n</table>"},
		{"T2 single row", "| a | b |", "<table>\n<tr>\n<td>a</td><td>b</td></tr>\n</table>"},
		{"L3 title", `[t](/u "the title")`, `<p><a href="/u" title="the title">t</a></p>`},
		{"L3 single quotes", `[t](/u 'it "is"')`, `<p><a href="/u" title="it &quot;is&quot;">t</a></p>`},
		{"L3 parentheses", "[p](/a_(b)) after", `<p><a href="/a_(b)">p</a> after</p>`},
		{"L3 angle brackets", "[p](</a b>)", `<p><a href="/a b">p</a></p>`},
		{"L3 spaces kept", "[f](my file.pdf)", `<p><a href="my file.pdf">f</a></p>`},
		{"L3 two links", "[a](/x) and [b](/y)", `<p><a href="/x">a</a> and <a href="/y">b</a></p>`},
		{"L3 url text", "[](/a_(b))", `<p><a href="/a_(b)">/a_(b)</a></p>`},
		{"X3 data block", "a\n\n{\nkey value\n}\n\nb", "<p>a</p>\n<p>b</p>"},
	} {
		d, _ := New(c.in)
		if got := strings.TrimSpace(d.Html()); got != c.want {
			t.Errorf("%s: %q\n got: %q\nwant: %q", c.name, c.in, got, c.want)
		}
	}
}

// Headers and tables inside quotes or lists are not part of the data view.
func TestDataTopLevelOnly(t *testing.T) {
	d, _ := New("# Top\n> # Inner\n## Sub\n")
	s := d.Structure().Show()
	if strings.Contains(s, "inner") || !strings.Contains(s, "sub") {
		t.Errorf("structure: %s", s)
	}
}
