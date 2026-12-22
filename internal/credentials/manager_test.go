package credentials

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matwings/matvenus-cli/internal/privatefs"
)

type fakeVault struct {
	data             map[string][]byte
	err              error
	afterSet         func()
	calls            int
	lostWriteReceipt bool
}

func (v *fakeVault) Get(_ context.Context, origin, slot string) ([]byte, error) {
	v.calls++
	return append([]byte(nil), v.data[origin+"/"+slot]...), v.err
}
func (v *fakeVault) Set(_ context.Context, origin, slot string, data []byte) error {
	v.calls++
	if v.err != nil {
		return v.err
	}
	if v.data == nil {
		v.data = make(map[string][]byte)
	}
	v.data[origin+"/"+slot] = append([]byte(nil), data...)
	if v.afterSet != nil {
		v.afterSet()
	}
	if v.lostWriteReceipt {
		return errors.New("native write receipt lost")
	}
	return nil
}
func (v *fakeVault) Delete(_ context.Context, origin, slot string) error {
	v.calls++
	if v.err != nil {
		return v.err
	}
	delete(v.data, origin+"/"+slot)
	return nil
}

func TestStoreSelectionIsolationAndLogout(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	v := &fakeVault{}
	m := &Manager{Vault: v}
	a, b := "https://a.example", "https://b.example"
	if key, source, e := m.Load(ctx, dir, a); e != nil || key != "" || source != "none" || v.calls != 0 {
		t.Fatal("absent marker probed native store", e)
	}
	if e := m.Save(ctx, dir, a, "system-a", "system"); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "credentials", filename(a))
	marker, err := os.ReadFile(path)
	if err != nil || bytes.Contains(marker, []byte("system-a")) || bytes.Contains(marker, []byte(`"key"`)) {
		t.Fatal("native Key leaked to local marker", err)
	}
	if e := m.Save(ctx, dir, b, "system-b", "system"); e != nil {
		t.Fatal(e)
	}
	if e := m.Save(ctx, dir, a, "file-a", "file"); e != nil {
		t.Fatal(e)
	}
	// An inactive old native item must not override an explicit file choice.
	if key, source, e := m.Load(ctx, dir, a); e != nil || key != "file-a" || source != "file" {
		t.Fatal(source, e)
	}
	if e := m.Delete(ctx, dir, a); e != nil {
		t.Fatal(e)
	}
	if len(v.data) != 1 {
		t.Fatal("logout crossed origins or left inactive Key")
	}
	if key, source, e := m.Load(ctx, dir, a); e != nil || key != "" || source != "none" {
		t.Fatal("Key resurrected", e)
	}
	if key, source, e := m.Load(ctx, dir, b); e != nil || key != "system-b" || source != "system" {
		t.Fatal("other origin changed", e)
	}
	if e := m.Delete(ctx, dir, a); e != nil {
		t.Fatal("logout is not idempotent", e)
	}
}

func TestNativeFailurePreservesFileAndNeverFallsBack(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://a.example"
	v := &fakeVault{}
	m := &Manager{Vault: v}
	if e := m.Save(ctx, dir, origin, "old-file", "file"); e != nil {
		t.Fatal(e)
	}
	v.err = errors.New("secret-that-must-not-escape")
	if e := m.Save(ctx, dir, origin, "new-system", "system"); e == nil || strings.Contains(e.Message, "secret-that") {
		t.Fatal("native failure escaped")
	}
	if key, source, e := m.Load(ctx, dir, origin); e != nil || key != "old-file" || source != "file" {
		t.Fatal("failed switch replaced old Key", e)
	}
	if e := m.Delete(ctx, dir, origin); e == nil {
		t.Fatal("reported successful logout without native confirmation")
	}
	v.err = nil
	if e := m.Save(ctx, dir, origin, "new-system", "system"); e != nil {
		t.Fatal(e)
	}
	v.err = errors.New("unavailable")
	if key, _, e := m.Load(ctx, dir, origin); e == nil || key != "" {
		t.Fatal("native failure fell back to old file")
	}
	v.err = nil
	if e := m.Delete(ctx, dir, origin); e != nil {
		t.Fatal(e)
	}
	unsupported := &Manager{}
	if e := unsupported.Save(ctx, dir, origin, "key", "system"); e == nil {
		t.Fatal("unavailable native store silently used file")
	}
}

func TestNativePreflightFailureAllowsExplicitFileLogout(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://a.example"
	v := &fakeVault{err: errNativeWriteNotStarted}
	m := &Manager{Vault: v}
	if e := m.Save(ctx, dir, origin, "unwritten-key", "system"); e == nil {
		t.Fatal("Expected unavailable service")
	}
	if e := m.Save(ctx, dir, origin, "explicit-file-key", "file"); e != nil {
		t.Fatal(e)
	}
	if e := m.Delete(ctx, dir, origin); e != nil {
		t.Fatal("Preflight failure created an impossible cleanup requirement", e)
	}
	if key, source, e := m.Load(ctx, dir, origin); e != nil || key != "" || source != "none" {
		t.Fatal("File logout failed", e)
	}
}

func TestNativeWriteMarkerFailureKeepsPriorCredentialAndCleanup(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://a.example"
	path := filepath.Join(dir, "credentials", filename(origin))
	v := &fakeVault{}
	m := &Manager{Vault: v}
	if e := m.Save(ctx, dir, origin, "old-file", "file"); e != nil {
		t.Fatal(e)
	}
	// Fail marker publication after the native write. The prepared marker must
	// retain the old active source and remember the orphan native item's cleanup.
	v.afterSet = func() {
		if err := loosenTestFile(path); err != nil {
			t.Fatal(err)
		}
	}
	if e := m.Save(ctx, dir, origin, "inactive-new", "system"); e == nil {
		t.Fatal("marker failure ignored")
	}
	if err := restoreTestFile(path); err != nil {
		t.Fatal(err)
	}
	if key, source, e := m.Load(ctx, dir, origin); e != nil || key != "old-file" || source != "file" {
		t.Fatal("uncommitted native item became active", e)
	}
	if len(v.data) == 0 {
		t.Fatal("fault did not happen after native write")
	}
	if e := m.Delete(ctx, dir, origin); e != nil {
		t.Fatal(e)
	}
	if len(v.data) != 0 {
		t.Fatal("logout missed orphan native item")
	}
}

func TestLegacyFileAndMalformedNativeRecord(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://a.example"
	root, e := open(dir, true)
	if e != nil {
		t.Fatal(e)
	}
	if e := writeRecord(root, record{Version: 1, Origin: origin, Key: "legacy-key"}); e != nil {
		t.Fatal(e)
	}
	root.Close()
	v := &fakeVault{}
	m := &Manager{Vault: v}
	if key, source, e := m.Load(ctx, dir, origin); e != nil || key != "legacy-key" || source != "file" || v.calls != 0 {
		t.Fatal("legacy file changed", e)
	}
	if e := m.Save(ctx, dir, origin, "native-key", "system"); e != nil {
		t.Fatal(e)
	}
	for _, data := range [][]byte{
		[]byte(`{"version":1,"api_url":"https://b.example","key":"other-key"}`),
		[]byte(`{"version":1,"api_url":"https://a.example","key":"bad key"}`),
		bytes.Repeat([]byte("a"), 16385),
	} {
		for target := range v.data {
			v.data[target] = data
		}
		if key, _, e := m.Load(ctx, dir, origin); e == nil || key != "" {
			t.Fatal("accepted malformed native record")
		}
	}
}

func TestLostNativeWriteReceiptPreservesActiveSystemKey(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://a.example"
	v := &fakeVault{}
	m := &Manager{Vault: v}
	if e := m.Save(ctx, dir, origin, "original-key", "system"); e != nil {
		t.Fatal(e)
	}
	v.lostWriteReceipt = true
	if e := m.Save(ctx, dir, origin, "unconfirmed-key", "system"); e == nil {
		t.Fatal("Lost receipt treated as success")
	}
	if key, source, e := m.Load(ctx, dir, origin); e != nil || key != "original-key" || source != "system" {
		t.Fatal("Unknown native write changed active Key", e)
	}
	if len(v.data) != 2 {
		t.Fatal("Test did not write an inactive generation")
	}
	v.lostWriteReceipt = false
	if e := m.Save(ctx, dir, origin, "confirmed-key", "system"); e != nil {
		t.Fatal(e)
	}
	if key, _, e := m.Load(ctx, dir, origin); e != nil || key != "confirmed-key" || len(v.data) != 1 {
		t.Fatal("Confirmed switch failed to reconcile inactive items", e)
	}
	if e := m.Delete(ctx, dir, origin); e != nil || len(v.data) != 0 {
		t.Fatal("Logout left a native generation", e)
	}
}

func TestLegacySystemReferenceAndSwitch(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://a.example"
	data, _ := json.Marshal(record{Version: 1, Origin: origin, Key: "legacy-system"})
	v := &fakeVault{data: map[string][]byte{origin + "/": data}}
	m := &Manager{Vault: v}
	root, e := open(dir, true)
	if e != nil {
		t.Fatal(e)
	}
	if e := writeRecord(root, record{Version: 2, Origin: origin, Source: "system", NativeWritten: true}); e != nil {
		t.Fatal(e)
	}
	root.Close()
	if key, _, e := m.Load(ctx, dir, origin); e != nil || key != "legacy-system" {
		t.Fatal("Legacy system marker unreadable", e)
	}
	if e := m.Save(ctx, dir, origin, "new-system", "system"); e != nil {
		t.Fatal(e)
	}
	if len(v.data) != 1 || len(v.data[origin+"/"]) != 0 {
		t.Fatal("Legacy native item not reconciled")
	}
	if e := m.Delete(ctx, dir, origin); e != nil || len(v.data) != 0 {
		t.Fatal("Native logout failed", e)
	}
}

func TestInterruptedUnknownWriteKeepsOldReference(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://a.example"
	v := &fakeVault{}
	m := &Manager{Vault: v}
	if e := m.Save(context.Background(), dir, origin, "old-key", "system"); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v.afterSet = cancel
	v.lostWriteReceipt = true
	if e := m.Save(ctx, dir, origin, "interrupted-key", "system"); e == nil || e.Exit != 130 {
		t.Fatal("Wrong interruption result", e)
	}
	if key, _, e := m.Load(context.Background(), dir, origin); e != nil || key != "old-key" || len(v.data) != 2 {
		t.Fatal("Interruption lost old Key or cleanup intent", e)
	}
}

func TestCredentialWritesAcrossProcesses(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected local metadata unsupported")
	}
	if dir := os.Getenv("MATVENUS_CREDENTIAL_TEST_DIR"); dir != "" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		if e := (&Manager{}).Save(context.Background(), dir, "https://concurrent.example", "complete-record", "file"); e != nil {
			t.Fatal(e)
		}
		return
	}
	dir := filepath.Join(t.TempDir(), "private")
	// Each process writes once, like a CLI invocation. Start all four before
	// releasing the pipe so writes contend without a writer rejoining the round.
	for round := 1; round <= 10; round++ {
		if !t.Run(fmt.Sprintf("round-%02d", round), func(t *testing.T) {
			gate, release, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			defer release.Close()

			var commands [4]*exec.Cmd
			var outputs [len(commands)]bytes.Buffer
			for i := range commands {
				cmd := exec.Command(os.Args[0], "-test.run=^TestCredentialWritesAcrossProcesses$")
				cmd.Env = append(os.Environ(), "MATVENUS_CREDENTIAL_TEST_DIR="+dir)
				cmd.Stdin = gate
				cmd.Stdout, cmd.Stderr = &outputs[i], &outputs[i]
				if err = cmd.Start(); err != nil {
					release.Close()
					for _, started := range commands[:i] {
						started.Wait()
					}
					t.Fatal(err)
				}
				commands[i] = cmd
			}
			if err = release.Close(); err != nil {
				t.Error(err)
			}
			for i, cmd := range commands {
				if err = cmd.Wait(); err != nil {
					t.Error(err, outputs[i].String())
				}
			}
		}) {
			return
		}
	}
	if key, source, e := (&Manager{}).Load(context.Background(), dir, "https://concurrent.example"); e != nil || key != "complete-record" || source != "file" {
		t.Fatal("partial record after concurrent process writes", e)
	}
	data, err := os.ReadFile(filepath.Join(dir, "credentials", filename("https://concurrent.example")))
	var value map[string]any
	if err != nil || json.Unmarshal(data, &value) != nil {
		t.Fatal("corrupt JSON", err)
	}
}
