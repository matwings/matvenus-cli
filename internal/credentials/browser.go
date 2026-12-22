package credentials

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/matwings/matvenus-cli/internal/api"
)

type PendingCredential struct {
	LoginID string
	KeyID   string
	Key     string
}

func (m *Manager) InstallationID(ctx context.Context, dir, origin string) (string, *api.Error) {
	root, value, closeRecord, e := lockedRecord(ctx, dir, origin, true)
	if e != nil {
		return "", e
	}
	defer closeRecord()
	if value.InstallationID != "" {
		return value.InstallationID, nil
	}
	if e := value.initInstallation(); e != nil {
		return "", e
	}
	if e := writeRecord(root, *value); e != nil {
		return "", e
	}
	return value.InstallationID, nil
}

func (value *record) initInstallation() *api.Error {
	if value.InstallationID != "" {
		return nil
	}
	id, e := randomHex(32)
	if e != nil {
		return e
	}
	value.Version, value.InstallationID = 3, id
	return nil
}

func (m *Manager) LoadPending(ctx context.Context, dir, origin string) (*PendingCredential, *api.Error) {
	_, value, closeRecord, e := lockedRecord(ctx, dir, origin, false)
	if e != nil || value == nil {
		return nil, e
	}
	defer closeRecord()
	pending := value.PendingLogin
	if pending == nil {
		return nil, nil
	}
	key, e := m.loadKey(ctx, origin, pending.Source, pending.Key, pending.NativeSlot)
	if e != nil {
		return nil, e
	}
	return &PendingCredential{LoginID: pending.LoginID, KeyID: pending.KeyID, Key: key}, nil
}

func (m *Manager) StagePending(ctx context.Context, dir, origin, key, source, loginID, keyID string, expiresAt time.Time) (uint64, *api.Error) {
	if e := m.checkSave(ctx, key, source); e != nil {
		return 0, e
	}
	if !validPendingIdentity(loginID, keyID, expiresAt) {
		return 0, api.Local("CLI_PROTOCOL_ERROR", "Invalid staged browser login identity", 8)
	}
	root, value, closeRecord, e := lockedRecord(ctx, dir, origin, true)
	if e != nil {
		return 0, e
	}
	defer closeRecord()
	if e := value.initInstallation(); e != nil {
		return 0, e
	}
	if value.Generation == ^uint64(0) {
		return 0, failure()
	}
	var slot string
	if source == "system" {
		slot, e = m.saveNative(ctx, root, value, key)
		if e != nil {
			return 0, e
		}
		key = ""
	}
	value.Generation++
	value.PendingLogin = &pendingLoginRecord{
		LoginID: loginID, KeyID: keyID, Source: source, NativeSlot: slot, Key: key,
		ExpiresAt: expiresAt.UTC(), Generation: value.Generation,
	}
	if e := writeRecord(root, *value); e != nil {
		return 0, e
	}
	_ = m.cleanupNative(ctx, root, *value)
	return value.Generation, nil
}

func (m *Manager) ActivatePending(ctx context.Context, dir, origin, loginID, keyID string) (bool, string, *api.Error) {
	root, value, closeRecord, e := lockedRecord(ctx, dir, origin, false)
	if e != nil || value == nil {
		return false, "", e
	}
	defer closeRecord()
	pending := value.PendingLogin
	if !pending.matches(loginID, keyID) {
		return false, "", nil
	}
	value.Key, value.Source, value.NativeSlot, value.PendingLogin = pending.Key, pending.Source, pending.NativeSlot, nil
	if e := writeRecord(root, *value); e != nil {
		return false, "", e
	}
	_ = m.cleanupNative(ctx, root, *value)
	return true, value.Source, nil
}

func (m *Manager) ClearPending(ctx context.Context, dir, origin, loginID, keyID string) *api.Error {
	root, value, closeRecord, e := lockedRecord(ctx, dir, origin, false)
	if e != nil || value == nil {
		return e
	}
	defer closeRecord()
	if !value.PendingLogin.matches(loginID, keyID) {
		return nil
	}
	value.PendingLogin = nil
	if e := writeRecord(root, *value); e != nil {
		return e
	}
	_ = m.cleanupNative(ctx, root, *value)
	return nil
}

func (pending *pendingLoginRecord) matches(loginID, keyID string) bool {
	return pending != nil && pending.LoginID == loginID && pending.KeyID == keyID
}

func validPendingIdentity(loginID, keyID string, expiresAt time.Time) bool {
	return strings.TrimSpace(loginID) != "" && strings.TrimSpace(keyID) != "" && !expiresAt.IsZero()
}

func validBrowserMetadata(value record) bool {
	if len(value.InstallationID) != 64 || strings.Trim(value.InstallationID, "0123456789abcdef") != "" {
		return false
	}
	pending := value.PendingLogin
	if pending == nil {
		return true
	}
	_, offset := pending.ExpiresAt.Zone()
	if offset != 0 || !validPendingIdentity(pending.LoginID, pending.KeyID, pending.ExpiresAt) || pending.Generation == 0 || pending.Generation != value.Generation {
		return false
	}
	switch pending.Source {
	case "file":
		return validKey(pending.Key) && pending.NativeSlot == ""
	case "system":
		return pending.Key == "" && validSlot(pending.NativeSlot) && slices.Contains(value.NativeSlots, pending.NativeSlot) && pending.NativeSlot != value.NativeSlot
	default:
		return false
	}
}
