// Package submissions retains safe retry identities, never credentials or input bodies.
package submissions

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/matwings/matvenus-cli/internal/privatefs"
)

type Intent struct {
	Version     int    `json:"version"`
	Origin      string `json:"api_url"`
	AccountID   string `json:"account_id"`
	Operation   string `json:"operation"`
	Key         string `json:"submission_key"`
	Fingerprint string `json:"fingerprint"`
}
type Receipt struct {
	Intent Intent `json:"intent"`
	JobID  string `json:"job_id"`
}

var ErrConflict = errors.New("submission identity conflicts with saved record")

func NewKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "cli-" + hex.EncodeToString(b), nil
}
func stem(intent Intent) string {
	sum := sha256.Sum256([]byte(intent.Origin + "\x00" + intent.Operation + "\x00" + intent.Key))
	return hex.EncodeToString(sum[:])
}
func load(root *os.Root, name string, value any) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !safeRecord(root, name, info) || info.Size() > 8192 {
		return errors.New("invalid submission record")
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	if !safeRecordHandle(f) {
		return errors.New("Invalid opened submission record")
	}
	dec := json.NewDecoder(io.LimitReader(f, 8193))
	dec.DisallowUnknownFields()
	if err = dec.Decode(value); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid submission record")
	}
	return nil
}
func publish(root *os.Root, name string, value any) error {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	temp := ".submission-" + hex.EncodeToString(random)
	f, err := privatefs.CreateExclusive(root, temp)
	if err != nil {
		return err
	}
	defer f.Close()
	defer root.Remove(temp)
	if err = json.NewEncoder(f).Encode(value); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return commitRecord(root, temp, name)
}

// Prepare publishes a complete immutable identity before any submission request.
// Account is checked inside the record, not in the filename, to reject accidental
// reuse of one origin/key after switching accounts.
func Prepare(dir string, intent Intent) (string, error) {
	root, err := open(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name := stem(intent)
	if err = publish(root, name+".intent.json", intent); err != nil {
		return "", err
	}
	var existing Intent
	if err = load(root, name+".intent.json", &existing); err != nil {
		return "", err
	}
	if existing != intent {
		return "", ErrConflict
	}
	var receipt Receipt
	err = load(root, name+".receipt.json", &receipt)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if receipt.Intent != intent || receipt.JobID == "" {
		return "", ErrConflict
	}
	return receipt.JobID, nil
}
func Record(dir string, intent Intent, jobID string) error {
	root, err := open(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	wanted := Receipt{intent, jobID}
	name := stem(intent) + ".receipt.json"
	if err = publish(root, name, wanted); err != nil {
		return err
	}
	var actual Receipt
	if err = load(root, name, &actual); err != nil {
		return err
	}
	if actual != wanted {
		return ErrConflict
	}
	return nil
}
