package vdf

import (
	"strings"
	"testing"
)

func TestParseVDF(t *testing.T) {
	v := Parse("// note\n\"A\" { \"B\" \"x \\\"y\\\" C:\\\\z\" D e \"Empty\" \"\" \"N\" { \"k\" \"v\" } }")
	a := v.Child("a")
	if a == nil || a.Text("b") != `x "y" C:\z` || a.Text("D") != "e" || a.Child("n").Text("K") != "v" || a.Child("missing").Text("x") != "" {
		t.Errorf("%+v", v)
	}
	for _, s := range []string{"", "{", "}", `"a`, `"a" {`, strings.Repeat(`"a" {`, 100000), `"a" "b" }}}`} {
		Parse(s)
	}
}
