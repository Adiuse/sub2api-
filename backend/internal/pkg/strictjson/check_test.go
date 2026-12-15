package strictjson

import (
	"strings"
	"testing"
)

func TestStrictObject(t *testing.T) {
	if !Object([]byte(`{"input":"سلام","items":[1,true,null,{"a":"b"}]}`)) {
		t.Fatal("valid object rejected")
	}
	for _, raw := range []string{
		`null`, `[]`, `{}{}`, `{"a":[{"x":1,"X":2}]}`, `{"x":1,"\u0078":2}`,
		`{"stream":true,"ſtream":false}`, "{\"input\":\"\xff\"}",
		`{"a":` + strings.Repeat("[", 70) + "0" + strings.Repeat("]", 70) + "}",
	} {
		if Object([]byte(raw)) {
			t.Fatalf("invalid object accepted: %q", raw)
		}
	}
}
