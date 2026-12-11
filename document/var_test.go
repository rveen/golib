package document

import (
	"strings"
	"testing"

	"github.com/rveen/ogdl/v2"
)

// .var is disabled: the line is text, and the expression is not evaluated
// even with a context that would answer it.
func TestVarDisabled(t *testing.T) {
	called := false
	ctx := ogdl.New(nil)
	ctx.Set("f", func() string { called = true; return "SECRET" })
	ctx.Set("x", "VALUE")

	d, err := New("para\n\n.var f()\n\n.var x\n")
	if err != nil {
		t.Fatal(err)
	}
	d.Context = ctx
	h := d.Html()

	if called {
		t.Error(".var called a context function")
	}
	if strings.Contains(h, "SECRET") || strings.Contains(h, "VALUE") {
		t.Errorf(".var evaluated: %q", h)
	}
	if !strings.Contains(h, ".var x") {
		t.Errorf(".var line not shown as text: %q", h)
	}
}
