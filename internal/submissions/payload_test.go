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
	if bytes.Contains(a, []byte(`"max_amount"`)) {
		t.Fatalf("new CLI must omit max_amount: %s", a)
	}
	b, err := CanonicalJSON([]byte(`{"quote_id":null,"tool_id":"x","parameters":{"a":[true,null],"s":"<>&😀","n":9007199254740993}}`))
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("%s != %s: %v", a, b, err)
	}
	// Old CLI payloads carrying max_amount:null stay verbatim; the server normalizes
	// omitted and null to the same JobRequest value and idempotency fingerprint.
	legacy, err := CanonicalJSON([]byte(`{"quote_id":null,"max_amount":null,"tool_id":"x","parameters":{"a":[true,null],"s":"<>&😀","n":9007199254740993}}`))
	if err != nil || !bytes.Contains(legacy, []byte(`"max_amount":null`)) {
		t.Fatalf("legacy payload not preserved: %s: %v", legacy, err)
	}
	// Historical journal fingerprints keep the old max_amount:null normalization even
	// though the new wire payload omits max_amount; explicit values and differing input stay distinct.
	fpOmitted, err := FingerprintJSON([]byte(`{"parameters":{"n":9007199254740993,"s":"<>&\ud83d\ude00","a":[true,null]},"tool_id":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	fpNull, err := FingerprintJSON([]byte(`{"quote_id":null,"max_amount":null,"tool_id":"x","parameters":{"a":[true,null],"s":"<>&😀","n":9007199254740993}}`))
	if err != nil || !bytes.Equal(fpOmitted, fpNull) {
		t.Fatalf("historical fingerprint changed: %s != %s: %v", fpOmitted, fpNull, err)
	}
	if !bytes.Contains(fpOmitted, []byte(`"max_amount":null`)) {
		t.Fatalf("historical fingerprint lost legacy max_amount normalization: %s", fpOmitted)
	}
	fpExplicit, err := FingerprintJSON([]byte(`{"parameters":{"n":9007199254740993,"s":"<>&\ud83d\ude00","a":[true,null]},"tool_id":"x","max_amount":"5.00"}`))
	if err != nil || bytes.Equal(fpOmitted, fpExplicit) {
		t.Fatalf("explicit amount collided with omitted fingerprint")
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
	// Defaults and escaping may grow a request: bound the actual wire representation.
	if _, err := CanonicalJSON([]byte(`{"x":"` + strings.Repeat("a", 131050) + `"}`)); err == nil {
		t.Fatal("accepted oversized normalized input")
	}
}
