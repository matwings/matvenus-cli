package settings

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestConfigAtomicAndInvalidPreservesOld(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "settings")
	if e := Save(dir, Config{APIURL: "HTTPS://EXAMPLE.COM:443/"}); e != nil {
		t.Fatal(e)
	}
	conf, e := Load(dir)
	if e != nil || conf.APIURL != "https://example.com" {
		t.Fatal(conf, e)
	}
	if e := Save(dir, Config{APIURL: "https://user:secret@example.com"}); e == nil {
		t.Fatal("accepted credentials")
	}
	conf, e = Load(dir)
	if e != nil || conf.APIURL != "https://example.com" {
		t.Fatal("old config changed")
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := Save(dir, Config{APIURL: "https://example.org"}); e != nil {
				t.Error(e)
			}
			if _, e := Load(dir); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatal("temporary config remained")
	}
}
func TestConfigRejectsMalformed(t *testing.T) {
	dir := t.TempDir()
	for _, value := range []string{`{"version":2,"api_url":"https://example.com"}`, `{"version":1,"api_url":"https://example.com","key":"secret"}`, `{"version":1,"api_url":"http://example.com","allow_local_http":true}`, `{} {}`} {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, e := Load(dir); e == nil {
			t.Fatal("accepted malformed config")
		}
	}
}
