package dotidentity

import (
	"strings"
	"testing"
)

func TestCompoundID(t *testing.T) {
	for _, v := range []string{"owner~dot", strings.Repeat("a", 64) + "~" + strings.Repeat("b", 64), "owner-1~dot_2"} {
		if !Valid(v) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"", "dot", "owner~", "~dot", "owner~~dot", "owner~dot/other", "owner~dot?x", "owner~dot%2F", "owner~dot\n", strings.Repeat("a", 65) + "~dot", "-owner~dot", "owner~_dot", "owner~dot#fragment"} {
		if Valid(v) {
			t.Fatal(v)
		}
	}
}
