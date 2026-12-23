package submissions

import (
	"bytes"
	"strings"
	"testing"
)

func TestCanonicalInput(t *testing.T) {
	a, err := CanonicalJSON([]byte(`{"parameters":{"n":9007199254740993,"s":"<>&\ud83d\ude00","a":[true,null]},"tool_id":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(a, []byte(`"max_amount"`)) || bytes.Contains(a, []byte(`"quote_id"`)) {
		t.Fatal("unexpected extra fields")
	}
	b, err := CanonicalJSON([]byte(`{"tool_id":"x","parameters":{"a":[true,null],"s":"<>&😀","n":9007199254740993}}`))
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("%s != %s: %v", a, b, err)
	}
	if !bytes.Contains(a, []byte("9007199254740993")) {
		t.Fatal("numeric precision lost")
	}
	for _, raw := range []string{`{"x":1,"x":2}`, `{"x":{"a":1,"\u0061":2}}`, `{"x":NaN}`, `{"x":"\ud800"}`, `{"x":"\udc00"}`, `{"x":"\ud800\u0041"}`, `[]`, `{} {}`, "{\"x\":\"\xff\"}", `{"x":"` + strings.Repeat("a", 131072) + `"}`} {
		if _, err := CanonicalJSON([]byte(raw)); err == nil {
			t.Fatalf("accepted invalid input %.100s", raw)
		}
	}
	if _, err := CanonicalJSON([]byte(`{"x":"\\uD800"}`)); err != nil {
		t.Fatal(err)
	}

	if _, err := CanonicalJSON([]byte(`{"x":"` + strings.Repeat("\u2028", 25000) + `"}`)); err == nil {
		t.Fatal("accepted oversized normalized input")
	}
}
