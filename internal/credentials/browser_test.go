package credentials

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matwings/matvenus-cli/internal/privatefs"
)

func TestBrowserCredentialStagesAndActivatesOnlyMatchingLogin(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected credential storage unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://platform.example"
	vault := &fakeVault{}
	manager := &Manager{Vault: vault}
	expiry := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if e := manager.Save(ctx, dir, origin, "active-system-key", "system"); e != nil {
		t.Fatal(e)
	}
	id, e := manager.InstallationID(ctx, dir, origin)
	if e != nil || len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		t.Fatal("Invalid installation identifier", e)
	}
	if other, e := manager.InstallationID(ctx, dir, "https://other.example"); e != nil || other == id {
		t.Fatal("Did not isolate installation identifiers by origin", e)
	}
	first, e := manager.StagePending(ctx, dir, origin, "first-issued-key", "system", "first-login", "first-key-id", expiry)
	if e != nil || first == 0 || len(vault.data) != 2 {
		t.Fatal("Stage did not keep separate native references", e)
	}
	marker, err := os.ReadFile(filepath.Join(dir, "credentials", filename(origin)))
	if err != nil || bytes.Contains(marker, []byte(`"key"`)) || !bytes.Contains(marker, []byte(`"expires_at":"2027-01-01T00:00:00Z"`)) {
		t.Fatal("Native marker leaked a Key or missed the pending expiry", err)
	}
	if key, source, e := manager.Load(ctx, dir, origin); e != nil || key != "active-system-key" || source != "system" {
		t.Fatal("Staged key replaced the active Key", e)
	}
	manager = &Manager{Vault: vault}
	if pending, e := manager.LoadPending(ctx, dir, origin); e != nil || pending == nil || pending.Key != "first-issued-key" || pending.LoginID != "first-login" || pending.KeyID != "first-key-id" {
		t.Fatal("Fresh process could not read staged credential", e)
	}
	second, e := manager.StagePending(ctx, dir, origin, "second-issued-key", "file", "second-login", "second-key-id", expiry)
	if e != nil || second <= first || len(vault.data) != 1 {
		t.Fatal("New stage did not supersede the old stage", e)
	}
	if e := manager.ClearPending(ctx, dir, origin, "first-login", "first-key-id"); e != nil {
		t.Fatal(e)
	}
	for _, identity := range [][2]string{{"first-login", "first-key-id"}, {"second-login", "first-key-id"}, {"first-login", "second-key-id"}} {
		if activated, _, e := manager.ActivatePending(ctx, dir, origin, identity[0], identity[1]); e != nil || activated {
			t.Fatal("Stale confirmation switched the active Key", e)
		}
	}
	if activated, source, e := manager.ActivatePending(ctx, dir, origin, "second-login", "second-key-id"); e != nil || !activated || source != "file" {
		t.Fatal("Current pending credential not activated", e)
	}
	if key, _, e := manager.Load(ctx, dir, origin); e != nil || key != "second-issued-key" || len(vault.data) != 0 {
		t.Fatal("Did not switch active credential and clean the old native key", e)
	}
	if pending, e := manager.LoadPending(ctx, dir, origin); e != nil || pending != nil {
		t.Fatal("Activation did not clear the pending record", e)
	}
}

func TestBrowserCredentialLogoutPreservesInstallationAndCleansAllSlots(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected credential storage unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://platform.example"
	vault := &fakeVault{}
	manager := &Manager{Vault: vault}
	expiry := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if e := manager.Save(ctx, dir, origin, "active-key", "system"); e != nil {
		t.Fatal(e)
	}
	first, e := manager.StagePending(ctx, dir, origin, "pending-key", "system", "first-login", "first-id", expiry)
	if e != nil {
		t.Fatal(e)
	}
	id, e := manager.InstallationID(ctx, dir, origin)
	if e != nil || len(vault.data) != 2 {
		t.Fatal("Test did not create active and pending native keys", e)
	}
	if e := manager.Delete(ctx, dir, origin); e != nil || len(vault.data) != 0 {
		t.Fatal("Logout did not remove both native keys", e)
	}
	if key, source, e := manager.Load(ctx, dir, origin); e != nil || key != "" || source != "none" {
		t.Fatal("Logout left an active Key", e)
	}
	if pending, e := manager.LoadPending(ctx, dir, origin); e != nil || pending != nil {
		t.Fatal("Logout left a pending Key", e)
	}
	if activated, _, e := manager.ActivatePending(ctx, dir, origin, "first-login", "first-id"); e != nil || activated {
		t.Fatal("Late completion undid logout", e)
	}
	if after, e := manager.InstallationID(ctx, dir, origin); e != nil || after != id {
		t.Fatal("Logout changed installation identity", e)
	}
	second, e := manager.StagePending(ctx, dir, origin, "next-key", "file", "next-login", "next-id", expiry)
	if e != nil || second <= first {
		t.Fatal("Logout reset the local generation", e)
	}
	if e := manager.Save(ctx, dir, origin, "explicit-key", "file"); e != nil {
		t.Fatal(e)
	}
	if activated, _, e := manager.ActivatePending(ctx, dir, origin, "next-login", "next-id"); e != nil || activated {
		t.Fatal("Late confirmation replaced explicit login", e)
	}
	if key, _, e := manager.Load(ctx, dir, origin); e != nil || key != "explicit-key" {
		t.Fatal("Explicit-login credential did not remain active", e)
	}
}

func TestBrowserCredentialStageWithLostNativeReceiptPreservesExistingKeys(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Protected credential storage unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	origin := "https://platform.example"
	vault := &fakeVault{}
	manager := &Manager{Vault: vault}
	expiry := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if e := manager.Save(ctx, dir, origin, "active-key", "system"); e != nil {
		t.Fatal(e)
	}
	if _, e := manager.StagePending(ctx, dir, origin, "pending-key", "file", "first-login", "first-id", expiry); e != nil {
		t.Fatal(e)
	}
	vault.lostWriteReceipt = true
	if _, e := manager.StagePending(ctx, dir, origin, "lost-key", "system", "new-login", "new-id", expiry); e == nil || len(vault.data) != 2 {
		t.Fatal("Unconfirmed native write was not rejected or tracked")
	}
	if key, _, e := manager.Load(ctx, dir, origin); e != nil || key != "active-key" {
		t.Fatal("Failed native staging overwrote the active key", e)
	}
	if pending, e := manager.LoadPending(ctx, dir, origin); e != nil || pending == nil || pending.Key != "pending-key" {
		t.Fatal("Failed native staging erased the tracked pending key", e)
	}
	if e := manager.Delete(ctx, dir, origin); e != nil || len(vault.data) != 0 {
		t.Fatal("Logout missed the unconfirmed native write", e)
	}
}
