// Package settings stores non-sensitive API configuration separately from credentials.
package settings

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/privatefs"
)

type Config struct {
	Version        int    `json:"version"`
	APIURL         string `json:"api_url"`
	AllowLocalHTTP bool   `json:"allow_local_http"`
}

func Directory() (string, *api.Error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", api.Local("CLI_CONFIG_ERROR", "Cannot determine user configuration directory", 2)
	}
	return filepath.Join(base, "matvenus"), nil
}
func Load(dir string) (*Config, *api.Error) {
	root, err := os.OpenRoot(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, api.Local("CLI_CONFIG_ERROR", "Cannot open configuration directory", 2)
	}
	defer root.Close()
	info, err := root.Lstat("config.json")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, api.Local("CLI_CONFIG_ERROR", "Cannot read regular configuration file", 2)
	}
	f, err := root.Open("config.json")
	if err != nil {
		return nil, api.Local("CLI_CONFIG_ERROR", "Cannot read configuration", 2)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return nil, api.Local("CLI_CONFIG_ERROR", "Configuration exceeds its read limit", 2)
	}
	var conf Config
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&conf) != nil || dec.Decode(new(any)) != io.EOF || conf.Version != 1 {
		return nil, api.Local("CLI_CONFIG_ERROR", "Invalid configuration format", 2)
	}
	normalized, e := api.NormalizeOrigin(conf.APIURL, conf.AllowLocalHTTP)
	if e != nil {
		return nil, e
	}
	conf.APIURL = normalized
	return &conf, nil
}

// Save atomically replaces the entire non-sensitive record. Concurrent writers
// use distinct temporary names; the last completed replacement wins.
func Save(dir string, conf Config) *api.Error {
	normalized, e := api.NormalizeOrigin(conf.APIURL, conf.AllowLocalHTTP)
	if e != nil {
		return e
	}
	conf.APIURL = normalized
	conf.Version = 1
	if err := privatefs.MkdirAll(dir); err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot create configuration directory", 2)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return api.Local("CLI_CONFIG_ERROR", "Configuration directory must not be a symlink", 2)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot open configuration directory", 2)
	}
	defer root.Close()
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot allocate temporary configuration", 2)
	}
	temp := ".config-" + hex.EncodeToString(random)
	f, err := privatefs.CreateExclusive(root, temp)
	if err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot write configuration", 2)
	}
	defer root.Remove(temp)
	defer f.Close()
	if err = json.NewEncoder(f).Encode(conf); err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot encode configuration", 2)
	}
	if err = f.Sync(); err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot persist configuration", 2)
	}
	if err = f.Close(); err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot close configuration", 2)
	}
	if err = root.Rename(temp, "config.json"); err != nil {
		return api.Local("CLI_CONFIG_ERROR", "Cannot replace configuration", 2)
	}
	return nil
}
