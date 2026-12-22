package api

import "testing"

func TestOriginCanonicalization(t *testing.T) {
	for source, want := range map[string]string{"HTTPS://EXAMPLE.COM:0443/": "https://example.com", "https://example.com.": "https://example.com", "https://[0:0:0:0:0:0:0:1]:443/": "https://[::1]", "http://LOCALHOST:80/": "http://localhost", "http://127.0.0.1:8080": "http://127.0.0.1:8080"} {
		got, e := NormalizeOrigin(source, true)
		if e != nil || got != want {
			t.Fatalf("%s: %s %v", source, got, e)
		}
	}
	for _, source := range []string{"https://.", "https://[bad:ip]", "https://example.com:99999", "https://example.com?", "https://example.com/x", "https://secret@example.com", "http://example.com"} {
		if _, e := NormalizeOrigin(source, true); e == nil {
			t.Fatalf("accepted %s", source)
		}
	}
	if _, e := NormalizeOrigin("http://localhost", false); e == nil {
		t.Fatal("implicit HTTP")
	}
}
