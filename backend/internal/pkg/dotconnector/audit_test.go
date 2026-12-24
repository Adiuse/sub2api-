package dotconnector

import (
	"errors"
	"strings"
	"testing"
)

func TestAuditNeverReturnsRawReferenceOrError(t *testing.T) {
	b := fixtureBinding()
	id := "secret-looking-id"
	ref := auditReference(b, id)
	if len(ref) != 32 || strings.Contains(ref, id) || ref != auditReference(b, id) {
		t.Fatal(ref)
	}
	b.Key[0] ^= 1
	if ref == auditReference(b, id) {
		t.Fatal("reference not keyed")
	}
	if got := auditCode(errors.New("synthetic private raw upstream body")); got != "unavailable" {
		t.Fatal(got)
	}
}
