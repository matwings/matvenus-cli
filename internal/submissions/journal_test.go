package submissions

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

func TestJournalConcurrentRecoveryAndConflict(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config", "matvenus")
	intent := Intent{1, "https://example.test", "account-a", "jobs.submit", "stable-key", "hash-a"}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Prepare(dir, intent); err != nil {
				t.Error(err)
			}
			if err := Record(dir, intent, "job-a"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if job, err := Prepare(dir, intent); err != nil || job != "job-a" {
		t.Fatal(job, err)
	}
	for _, field := range []string{"account", "input"} {
		other := intent
		if field == "account" {
			other.AccountID = "account-b"
		} else {
			other.Fingerprint = "hash-b"
		}
		if _, err := Prepare(dir, other); !errors.Is(err, ErrConflict) {
			t.Fatalf("%s: %v", field, err)
		}
	}
	if err := Record(dir, intent, "job-b"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	other := intent
	other.Origin = "https://other.test"
	if job, err := Prepare(dir, other); err != nil || job != "" {
		t.Fatal(job, err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "submissions"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name()[0] == '.' {
			t.Fatal("temporary file leaked")
		}
	}
}

func TestJournalConcurrentProcessesAndRestart(t *testing.T) {
	intent := Intent{1, "https://process.example", "account-a", "jobs.submit", "process-key", "hash-a"}
	if dir := os.Getenv("MATVENUS_JOURNAL_TEST_DIR"); dir != "" {
		if _, err := Prepare(dir, intent); err != nil {
			t.Fatal(err)
		}
		if err := Record(dir, intent, "job-a"); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := filepath.Join(t.TempDir(), "private")
	commands := make([]*exec.Cmd, 4)
	for i := range commands {
		commands[i] = exec.Command(os.Args[0], "-test.run=^TestJournalConcurrentProcessesAndRestart$")
		commands[i].Env = append(os.Environ(), "MATVENUS_JOURNAL_TEST_DIR="+dir)
		if err := commands[i].Start(); err != nil {
			for _, started := range commands[:i] {
				started.Wait()
			}
			t.Fatal(err)
		}
	}
	for _, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Error("Concurrent journal process failed", err)
		}
	}
	if job, err := Prepare(dir, intent); err != nil || job != "job-a" {
		t.Fatal("Restart did not recover persisted receipt", err)
	}
}

func TestJournalRejectsCorruptAndUnavailableState(t *testing.T) {
	dir := t.TempDir()
	intent := Intent{1, "https://example.test", "a", "jobs.submit", "key", "hash"}
	if _, err := Prepare(dir, intent); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "submissions", stem(intent)+".intent.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(dir, intent); err == nil {
		t.Fatal("corrupt identity overwritten")
	}
	if err := os.WriteFile(filepath.Join(dir, "blocked"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(filepath.Join(dir, "blocked"), intent); err == nil {
		t.Fatal("accepted unavailable state")
	}
}

func TestLegacyJournalFingerprintReplayWithAttachmentsAndConflict(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TMP", temp)
	t.Setenv("TEMP", temp)
	attachment := filepath.Join(t.TempDir(), "seq.fasta")
	if err := os.WriteFile(attachment, []byte(">a\nACD\n"), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := SnapshotAttachments(context.Background(), map[string]string{"sequence": attachment})
	if err != nil {
		t.Fatal(err)
	}
	defer CloseAttachments(files)
	omitted := []byte(`{"tool_id":"x","tool_version":"v1","parameters":{"sequence":{"upload":"sequence"},"q":1}}`)
	legacyNull := []byte(`{"tool_id":"x","tool_version":"v1","parameters":{"sequence":{"upload":"sequence"},"q":1},"max_amount":null}`)
	legacyPayload, err := FingerprintJSON(legacyNull)
	if err != nil {
		t.Fatal(err)
	}
	newPayload, err := FingerprintJSON(omitted)
	if err != nil || !bytes.Equal(legacyPayload, newPayload) {
		t.Fatalf("historical fingerprint payload changed: %s != %s: %v", legacyPayload, newPayload, err)
	}
	oldFingerprint := InputFingerprint(legacyPayload, files)
	newFingerprint := InputFingerprint(newPayload, files)
	if oldFingerprint != newFingerprint {
		t.Fatal("omitted and legacy-null fingerprints differ with attachments")
	}
	dir := filepath.Join(t.TempDir(), "journal")
	legacyIntent := Intent{1, "https://example.test", "account-a", "jobs.submit", "stable-key", oldFingerprint}
	if _, err := Prepare(dir, legacyIntent); err != nil {
		t.Fatal(err)
	}
	if err := Record(dir, legacyIntent, "job-legacy"); err != nil {
		t.Fatal(err)
	}
	newIntent := legacyIntent
	newIntent.Fingerprint = newFingerprint
	if job, err := Prepare(dir, newIntent); err != nil || job != "job-legacy" {
		t.Fatalf("upgraded CLI could not replay legacy journal: %q %v", job, err)
	}
	wrong := []byte(`{"tool_id":"x","tool_version":"v1","parameters":{"sequence":{"upload":"sequence"},"q":2}}`)
	conflictPayload, err := FingerprintJSON(wrong)
	if err != nil {
		t.Fatal(err)
	}
	conflict := legacyIntent
	conflict.Fingerprint = InputFingerprint(conflictPayload, files)
	if _, err := Prepare(dir, conflict); !errors.Is(err, ErrConflict) {
		t.Fatalf("different meaning was not rejected: %v", err)
	}
	explicit := []byte(`{"tool_id":"x","tool_version":"v1","parameters":{"sequence":{"upload":"sequence"},"q":1},"max_amount":"5.00"}`)
	explicitPayload, err := FingerprintJSON(explicit)
	if err != nil {
		t.Fatal(err)
	}
	explicitIntent := legacyIntent
	explicitIntent.Fingerprint = InputFingerprint(explicitPayload, files)
	if _, err := Prepare(dir, explicitIntent); !errors.Is(err, ErrConflict) {
		t.Fatalf("explicit amount was not rejected as a different meaning: %v", err)
	}
}
