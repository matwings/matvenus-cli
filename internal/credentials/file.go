// Package credentials isolates stored credentials by API origin.
package credentials

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/privatefs"
)

func failure() *api.Error {
	return api.Local("CLI_CREDENTIAL_STORE_ERROR", "Cannot access protected credential storage; use environment credentials", 2)
}
func open(dir string, create bool) (*os.Root, *api.Error) {
	if !privatefs.Supported() {
		if !create {
			if _, err := os.Lstat(dir); os.IsNotExist(err) {
				return nil, nil
			}
		}
		return nil, failure()
	}
	if create {
		if err := privatefs.MkdirAll(dir); err != nil {
			return nil, failure()
		}
	}
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		if create {
			return nil, failure()
		}
		return nil, nil
	}
	if err != nil || !privatefs.Protected(info, dir, true) {
		return nil, failure()
	}
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return nil, failure()
	}
	defer parent.Close()
	info, err = parent.Stat(".")
	if err != nil || !privatefs.Protected(info, dir, true) {
		return nil, failure()
	}
	if create {
		if err = privatefs.Mkdir(parent, "credentials"); err != nil && !os.IsExist(err) {
			return nil, failure()
		}
	}
	info, err = parent.Lstat("credentials")
	if os.IsNotExist(err) {
		if create {
			return nil, failure()
		}
		return nil, nil
	}
	if err != nil || !privatefs.Protected(info, filepath.Join(dir, "credentials"), true) {
		return nil, failure()
	}
	root, err := parent.OpenRoot("credentials")
	if err != nil {
		return nil, failure()
	}
	info, err = root.Stat(".")
	if err != nil || !privatefs.Protected(info, filepath.Join(dir, "credentials"), true) {
		root.Close()
		return nil, failure()
	}
	return root, nil
}
func filename(origin string) string {
	hash := sha256.Sum256([]byte(origin))
	return hex.EncodeToString(hash[:]) + ".json"
}
func validKey(key string) bool {
	return len(key) > 0 && len(key) <= 4096 && !strings.ContainsAny(key, " \t\r\n\x00")
}

type record struct {
	Version        int                 `json:"version"`
	Origin         string              `json:"api_url"`
	Key            string              `json:"key,omitempty"`
	Source         string              `json:"source,omitempty"`
	NativeWritten  bool                `json:"native_written,omitempty"`
	NativeSlot     string              `json:"native_slot,omitempty"`
	NativeSlots    []string            `json:"native_slots,omitempty"`
	InstallationID string              `json:"installation_id,omitempty"`
	Generation     uint64              `json:"generation,omitempty"`
	PendingLogin   *pendingLoginRecord `json:"pending_login,omitempty"`
}

type pendingLoginRecord struct {
	LoginID    string    `json:"login_id"`
	KeyID      string    `json:"key_id"`
	Source     string    `json:"source"`
	NativeSlot string    `json:"native_slot,omitempty"`
	Key        string    `json:"key,omitempty"`
	ExpiresAt  time.Time `json:"expires_at"`
	Generation uint64    `json:"generation"`
}

const maxRecordBytes = 16384

func decodeRecord(reader io.Reader, origin string) (*record, *api.Error) {
	var value record
	decoder := json.NewDecoder(io.LimitReader(reader, maxRecordBytes+1))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF || value.Origin != origin {
		return nil, failure()
	}
	legacy := value.InstallationID == "" && value.Generation == 0 && value.PendingLogin == nil
	if value.Version == 1 && legacy && value.Source == "" && !value.NativeWritten && value.NativeSlot == "" && len(value.NativeSlots) == 0 && validKey(value.Key) {
		return &value, nil
	}
	if ((value.Version == 2 && legacy) || (value.Version == 3 && validBrowserMetadata(value))) && validNativeMetadata(value) {
		switch value.Source {
		case "file":
			if validKey(value.Key) {
				return &value, nil
			}
		case "system":
			if value.Key == "" && value.NativeWritten {
				return &value, nil
			}
		case "none":
			if value.Key == "" {
				return &value, nil
			}
		}
	}
	return nil, failure()
}

func readRecord(root *os.Root, origin string) (*record, *api.Error) {
	name := filename(origin)
	info, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !privatefs.Protected(info, filepath.Join(root.Name(), name), false) {
		return nil, failure()
	}
	f, err := root.OpenFile(name, os.O_RDONLY|privatefs.NoFollowFlag(), 0)
	if err != nil {
		return nil, failure()
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !privatefs.ProtectedFile(f, false) || actual.Size() > maxRecordBytes {
		return nil, failure()
	}
	return decodeRecord(f, origin)
}
func writeRecord(root *os.Root, value record) *api.Error {
	data, err := json.Marshal(value)
	if err != nil || len(data)+1 > maxRecordBytes {
		return failure()
	}
	name := filename(value.Origin)
	if info, err := root.Lstat(name); err == nil {
		if !privatefs.Protected(info, filepath.Join(root.Name(), name), false) {
			return failure()
		}
	} else if !os.IsNotExist(err) {
		return failure()
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return failure()
	}
	temp := ".credential-" + hex.EncodeToString(random)
	f, err := privatefs.CreateExclusive(root, temp)
	if err != nil {
		return failure()
	}
	defer root.Remove(temp)
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil || f.Sync() != nil {
		return failure()
	}
	if f.Close() != nil {
		return failure()
	}
	if root.Rename(temp, name) != nil {
		return failure()
	}
	return nil
}

// A nonempty slot has its own native item. Empty slots preserve the original
// macOS fixed-origin item for backwards-compatible reads and cleanup.
func nativeFilename(origin, slot string) string {
	if slot == "" {
		return filename(origin)
	}
	return filename(origin + "\x00" + slot)
}
