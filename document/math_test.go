package document

import (
	"strings"
	"testing"
)

// Math: $…$ inline and $$…$$ display (Pandoc's tex_math_dollars), sent to
// the page as TeX between \( \) or \[ \] for a script to typeset.
func TestMath(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		// Inline
		{"inline", "$a_1 + b_1 = c^2$", `<p><span class="math inline">\(a_1 + b_1 = c^2\)</span></p>`},
		{"no emphasis inside", "$x*y*z$ and $a_b_c$", `<p><span class="math inline">\(x*y*z\)</span> and <span class="math inline">\(a_b_c\)</span></p>`},
		{"emphasis around", "*see $a_b$*", `<p><em>see <span class="math inline">\(a_b\)</span></em></p>`},
		{"underscores around", "_$x$_", `<p><em><span class="math inline">\(x\)</span></em></p>`},
		{"backslashes kept", `$\{a\} \, \frac{1}{2} \\ b$`, `<p><span class="math inline">\(\{a\} \, \frac{1}{2} \\ b\)</span></p>`},
		{"html escaped", "$a<b & c>d$", `<p><span class="math inline">\(a&lt;b &amp; c&gt;d\)</span></p>`},
		{"no link inside", "$[a](b)$", `<p><span class="math inline">\([a](b)\)</span></p>`},
		{"escaped dollar inside", `$a\$b$`, `<p><span class="math inline">\(a\$b\)</span></p>`},
		{"across lines", "$a +\nb$", "<p><span class=\"math inline\">\\(a +\nb\\)</span></p>"},
		{"no hard break inside", "$a  \nb$", "<p><span class=\"math inline\">\\(a  \nb\\)</span></p>"},
		{"hard break outside", "a  \n$b$", "<p>a<br />\n<span class=\"math inline\">\\(b\\)</span></p>"},

		// Dollars that are text
		{"prices", "$20 and $30", "<p>$20 and $30</p>"},
		{"space after opening", "$ x$", "<p>$ x$</p>"},
		{"space before closing", "$x $", "<p>$x $</p>"},
		{"digit after closing", "$x$1", "<p>$x$1</p>"},
		{"lone", "costs $5.", "<p>costs $5.</p>"},
		{"escaped", `\$x$ and \$`, "<p>$x$ and $</p>"},
		{"empty display", "$$$$", "<p>$$$$</p>"},
		{"unclosed display", "a $$ b", "<p>a $$ b</p>"},

		// Code spans and math: whichever opens first
		{"code wins", "`$x$`", "<p><code>$x$</code></p>"},
		{"math wins", "$`a`$", "<p><span class=\"math inline\">\\(`a`\\)</span></p>"},
		{"escaped backslash then code", "\\\\`a`", "<p>\\<code>a</code></p>"},

		// Display math inline in a paragraph
		{"display in text", "a $$x^2$$ b", `<p>a <span class="math display">\[x^2\]</span> b</p>`},
		{"display then text", "$$\nx\n$$ and y", "<p><span class=\"math display\">\\[\nx\n\\]</span> and y</p>"},

		// Display math blocks
		{"block", "$$\nx = 1\n$$", "<div class=\"math display\">\\[\nx = 1\n\\]</div>"},
		{"block one line", "$$ x $$", `<div class="math display">\[ x \]</div>`},
		{"block not markdown", "$$\nx\n+ y\n- z\n> w\n|v|\n# u\n$$", "<div class=\"math display\">\\[\nx\n+ y\n- z\n&gt; w\n|v|\n# u\n\\]</div>"},
		{"block rows", "$$\n\\begin{aligned} a &= b \\\\\nc &= d \\end{aligned}\n$$", "<div class=\"math display\">\\[\n\\begin{aligned} a &amp;= b \\\\\nc &amp;= d \\end{aligned}\n\\]</div>"},
		{"block closed on a line", "$$ a\nb $$", "<div class=\"math display\">\\[ a\nb \\]</div>"},
		{"block ends paragraph", "a\n$$\nx\n$$\nb", "<p>a</p>\n<div class=\"math display\">\\[\nx\n\\]</div>\n<p>b</p>"},
		{"block unclosed", "$$\nx\n\ny", "<p>$$\nx</p>\n<p>y</p>"},
		{"unclosed in paragraph", "a\n$$\nb", "<p>a\n$$\nb</p>"},
		{"display with text in paragraph", "a\n$$\nx\n$$ and y", "<p>a\n<span class=\"math display\">\\[\nx\n\\]</span> and y</p>"},
		{"display with text not markdown", "$$\n- x\n> y\n$$.", "<p><span class=\"math display\">\\[\n- x\n&gt; y\n\\]</span>.</p>"},
		{"block after display with text", "$$a$$ b\n$$\nc\n$$", "<p><span class=\"math display\">\\[a\\]</span> b</p>\n<div class=\"math display\">\\[\nc\n\\]</div>"},
		{"block in item", "- a\n\n  $$\n  - x\n  $$", "<ul>\n<li>\n<p>a</p>\n<div class=\"math display\">\\[\n- x\n\\]</div>\n</li>\n</ul>"},
		{"block in quote", "> $$\n> - x\n> $$", "<blockquote>\n<div class=\"math display\">\\[\n- x\n\\]</div>\n</blockquote>"},
		{"code block keeps dollars", "```\n$x$\n```", "<pre class='code'>\n$x$\n</pre>"},

		// Elsewhere
		{"header", "## Energy $E_0$", `<h2 id="energy_e_0">Energy <span class="math inline">\(E_0\)</span></h2>`},
		{"list item", "- $a_1$\n- $b_1$", "<ul>\n<li><span class=\"math inline\">\\(a_1\\)</span></li>\n<li><span class=\"math inline\">\\(b_1\\)</span></li>\n</ul>"},
		{"table cell", "| $|x|$ | a \\| b |", "<table>\n<tr>\n<td><span class=\"math inline\">\\(|x|\\)</span></td><td>a | b</td></tr>\n</table>"},
		{"table prices", "| $5 | $6 |", "<table>\n<tr>\n<td>$5</td><td>$6</td></tr>\n</table>"},
	} {
		d, _ := New(c.in)
		if got := strings.TrimSpace(d.Html()); got != c.want {
			t.Errorf("%s: %q\n got: %q\nwant: %q", c.name, c.in, got, c.want)
		}
	}
}
