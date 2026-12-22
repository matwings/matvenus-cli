package submissions

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAttachmentSnapshotAndContentIdentity(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TMP", temp)
	t.Setenv("TEMP", temp)
	source := filepath.Join(t.TempDir(), "source.fasta")
	if err := os.WriteFile(source, []byte(">a\nACD\n"), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := SnapshotAttachments(context.Background(), map[string]string{"sequence": source})
	if err != nil {
		t.Fatal(err)
	}
	defer CloseAttachments(files)
	payload := []byte(`{"parameters":{"sequence":{"upload":"sequence"}}}`)
	original := InputFingerprint(payload, files)
	if err := os.WriteFile(source, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(io.NewSectionReader(files[0].File, 0, files[0].Size))
	if err != nil || string(data) != ">a\nACD\n" {
		t.Fatal(string(data), err)
	}
	entries, err := os.ReadDir(temp)
	if err != nil || len(entries) != 0 {
		t.Fatal("named private snapshot leaked", entries, err)
	}
	renamed := filepath.Join(t.TempDir(), "renamed.fasta")
	if err := os.WriteFile(renamed, data, 0600); err != nil {
		t.Fatal(err)
	}
	again, err := SnapshotAttachments(context.Background(), map[string]string{"sequence": renamed})
	if err != nil {
		t.Fatal(err)
	}
	defer CloseAttachments(again)
	if InputFingerprint(payload, again) != original {
		t.Fatal("path changed content identity")
	}
	changed, err := SnapshotAttachments(context.Background(), map[string]string{"sequence": source})
	if err != nil {
		t.Fatal(err)
	}
	defer CloseAttachments(changed)
	if InputFingerprint(payload, changed) == original {
		t.Fatal("changed content retained identity")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SnapshotAttachments(ctx, map[string]string{"sequence": source}); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err := SnapshotAttachments(context.Background(), map[string]string{"payload": source}); err == nil {
		t.Fatal("accepted reserved part")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(source, link); err != nil {
		t.Skip("Symlink creation requires native privilege")
	}
	if _, err := SnapshotAttachments(context.Background(), map[string]string{"sequence": link}); err == nil {
		t.Fatal("accepted symlink")
	}
}

func TestAttachmentSnapshotProcessExitCleanup(t *testing.T) {
	if source := os.Getenv("MATVENUS_SNAPSHOT_TEST_SOURCE"); source != "" {
		files, err := SnapshotAttachments(context.Background(), map[string]string{"sequence": source})
		if err != nil {
			t.Fatal(err)
		}
		defer CloseAttachments(files)
		if err := os.WriteFile(os.Getenv("MATVENUS_SNAPSHOT_TEST_READY"), []byte("ready"), 0600); err != nil {
			t.Fatal(err)
		}
		// Keep only the owned snapshot handle live until this test process dies.
		time.Sleep(30 * time.Second)
		return
	}
	base := t.TempDir()
	snapshotDir := filepath.Join(base, "snapshots")
	if err := os.Mkdir(snapshotDir, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(base, "source.fasta")
	if err := os.WriteFile(source, []byte(">private\nACD\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(base, "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestAttachmentSnapshotProcessExitCleanup$")
	cmd.Env = append(os.Environ(), "TMPDIR="+snapshotDir, "TMP="+snapshotDir, "TEMP="+snapshotDir, "MATVENUS_SNAPSHOT_TEST_SOURCE="+source, "MATVENUS_SNAPSHOT_TEST_READY="+ready)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Owned snapshot process did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	entries, err := os.ReadDir(snapshotDir)
	if err != nil || len(entries) != 0 {
		t.Fatal("Process death left a named research snapshot", err)
	}
}
