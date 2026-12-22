package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/matwings/matvenus-cli/internal/api"
)

// Vault holds sealed, origin-bound records in the native secret store. A missing
// item returns nil data. Implementations never include records in their errors.
type Vault interface {
	Get(ctx context.Context, origin, slot string) ([]byte, error)
	Set(ctx context.Context, origin, slot string, data []byte) error
	Delete(ctx context.Context, origin, slot string) error
}

// errNativeWriteNotStarted identifies a failure before any native mutation was
// sent. Other failures retain the conservative cleanup obligation.
var errNativeWriteNotStarted = errors.New("native credential write not started")

type Manager struct{ Vault Vault }

func New() *Manager { return &Manager{Vault: nativeVault()} }

func nativeFailure(ctx context.Context) *api.Error {
	if ctx.Err() != nil {
		return api.Local("CLI_INTERRUPTED", "Credential operation interrupted", 130)
	}
	return api.Local("CLI_CREDENTIAL_STORE_ERROR", "System secret storage is unavailable; explicitly select --credential-store file or use environment credentials", 2)
}

func lockedRecord(ctx context.Context, dir, origin string, create bool) (*os.Root, *record, func(), *api.Error) {
	root, e := open(dir, create)
	if e != nil || root == nil {
		return nil, nil, nil, e
	}
	unlock, e := lock(ctx, root, origin)
	if e != nil {
		root.Close()
		return nil, nil, nil, e
	}
	closeRecord := func() { unlock(); root.Close() }
	value, e := readRecord(root, origin)
	if e != nil || (value == nil && !create) {
		closeRecord()
		return nil, nil, nil, e
	}
	if value == nil {
		value = &record{Version: 2, Origin: origin, Source: "none"}
	} else if value.Version == 1 {
		value.Version, value.Source = 2, "file"
	}
	return root, value, closeRecord, nil
}

func (m *Manager) Load(ctx context.Context, dir, origin string) (string, string, *api.Error) {
	_, value, closeRecord, e := lockedRecord(ctx, dir, origin, false)
	if e != nil || value == nil {
		return "", "none", e
	}
	defer closeRecord()
	key, e := m.loadKey(ctx, origin, value.Source, value.Key, value.NativeSlot)
	if e != nil {
		return "", "", e
	}
	if key == "" {
		return "", "none", nil
	}
	return key, value.Source, nil
}

func (m *Manager) loadKey(ctx context.Context, origin, source, fileKey, slot string) (string, *api.Error) {
	if source != "system" {
		return fileKey, nil
	}
	if m.Vault == nil {
		return "", nativeFailure(ctx)
	}
	data, err := m.Vault.Get(ctx, origin, slot)
	if err != nil {
		return "", nativeFailure(ctx)
	}
	if len(data) == 0 {
		return "", nil
	}
	sealed, e := decodeRecord(bytes.NewReader(data), origin)
	if e != nil || len(data) > maxRecordBytes || sealed.Version != 1 {
		return "", failure()
	}
	return sealed.Key, nil
}

func (m *Manager) checkSave(ctx context.Context, key, source string) *api.Error {
	if source != "file" && source != "system" {
		return api.Local("CLI_USAGE_ERROR", "Credential store must be system or file", 2)
	}
	if !validKey(key) {
		return api.Local("AUTH_INVALID", "Invalid API Key", 3)
	}
	if source == "system" && m.Vault == nil {
		return nativeFailure(ctx)
	}
	return nil
}

func (m *Manager) Save(ctx context.Context, dir, origin, key, source string) *api.Error {
	if e := m.checkSave(ctx, key, source); e != nil {
		return e
	}
	root, value, closeRecord, e := lockedRecord(ctx, dir, origin, true)
	if e != nil {
		return e
	}
	defer closeRecord()
	var slot string
	if source == "system" {
		slot, e = m.saveNative(ctx, root, value, key)
		if e != nil {
			return e
		}
		key = ""
	}
	value.Key, value.Source, value.NativeSlot, value.PendingLogin = key, source, slot, nil
	if e = writeRecord(root, *value); e != nil {
		return e
	}
	if source == "system" {
		_ = m.cleanupNative(ctx, root, *value)
	}
	return nil
}

func (value record) nativeSlots() []string {
	if value.NativeWritten && len(value.NativeSlots) == 0 {
		return []string{""}
	}
	return value.NativeSlots
}

func randomHex(size int) (string, *api.Error) {
	id := make([]byte, size)
	if _, err := rand.Read(id); err != nil {
		return "", failure()
	}
	return hex.EncodeToString(id), nil
}

func (m *Manager) saveNative(ctx context.Context, root *os.Root, value *record, key string) (string, *api.Error) {
	data, _ := json.Marshal(record{Version: 1, Origin: value.Origin, Key: key})
	if len(data) > maxRecordBytes {
		return "", failure()
	}
	slots := value.nativeSlots()
	if len(slots) >= 32 {
		return "", api.Local("CLI_CREDENTIAL_STORE_ERROR", "Stored credentials need cleanup; make system storage available and run logout", 2)
	}
	slot, e := randomHex(16)
	if e != nil {
		return "", e
	}
	prepared := *value
	prepared.NativeWritten = true
	prepared.NativeSlots = append(append([]string(nil), slots...), slot)
	if e = writeRecord(root, prepared); e != nil {
		return "", e
	}
	if err := m.Vault.Set(ctx, value.Origin, slot, data); err != nil {
		if errors.Is(err, errNativeWriteNotStarted) {
			if e = writeRecord(root, *value); e != nil {
				return "", e
			}
		}
		return "", nativeFailure(ctx)
	}
	*value = prepared
	return slot, nil
}

func (m *Manager) Delete(ctx context.Context, dir, origin string) *api.Error {
	root, value, closeRecord, e := lockedRecord(ctx, dir, origin, false)
	if e != nil || value == nil {
		return e
	}
	defer closeRecord()
	if value.Source != "none" || value.PendingLogin != nil {
		value.Key, value.Source, value.NativeSlot, value.PendingLogin = "", "none", "", nil
		if e := writeRecord(root, *value); e != nil {
			return e
		}
	}
	return m.cleanupNative(ctx, root, *value)
}

func (m *Manager) cleanupNative(ctx context.Context, root *os.Root, value record) *api.Error {
	slots := value.nativeSlots()
	kept := make([]string, 0, len(slots))
	var cleanupError *api.Error
	for _, slot := range slots {
		pending := value.PendingLogin
		if cleanupError != nil || (value.Source == "system" && value.NativeSlot == slot) || (pending != nil && pending.Source == "system" && pending.NativeSlot == slot) {
			kept = append(kept, slot)
			continue
		}
		if ctx.Err() != nil || m.Vault == nil || m.Vault.Delete(ctx, value.Origin, slot) != nil {
			cleanupError = nativeFailure(ctx)
			kept = append(kept, slot)
		}
	}
	if len(kept) < len(slots) {
		value.NativeSlots, value.NativeWritten = kept, len(kept) > 0
		if e := writeRecord(root, value); e != nil {
			return e
		}
	}
	return cleanupError
}

func validNativeMetadata(value record) bool {
	if len(value.NativeSlots) > 32 || value.NativeSlot != "" && !validSlot(value.NativeSlot) {
		return false
	}
	seen := map[string]bool{}
	for _, slot := range value.NativeSlots {
		if slot != "" && !validSlot(slot) || seen[slot] {
			return false
		}
		seen[slot] = true
	}
	if !value.NativeWritten && (value.NativeSlot != "" || len(value.NativeSlots) != 0) {
		return false
	}
	if value.Source != "system" && value.NativeSlot != "" {
		return false
	}
	if value.Source == "system" && len(value.NativeSlots) > 0 && !seen[value.NativeSlot] {
		return false
	}
	return true
}
func validSlot(slot string) bool {
	return len(slot) == 32 && strings.Trim(slot, "0123456789abcdef") == ""
}
