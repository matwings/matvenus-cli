package credentials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const credentialChunkSize = 2560 // Windows CRED_MAX_CREDENTIAL_BLOB_SIZE.
const maxCredentialChunks = 7    // ceil(16384 / 2560).

// Native parts adapt the OS blob limit while the manager owns atomic reference
// publication. A missing part returns nil; errors never contain part contents.
type credentialParts interface {
	Read(context.Context, string) ([]byte, error)
	Write(context.Context, string, []byte) error
	Delete(context.Context, string) error
}
type chunkedVault struct{ parts credentialParts }
type chunkManifest struct {
	Version int    `json:"version"`
	Length  int    `json:"length"`
	Chunks  int    `json:"chunks"`
	SHA256  string `json:"sha256"`
}

func nativeTarget(origin, slot string) string {
	return "MatwingsVenusOpenPlatformCLI/" + nativeFilename(origin, slot)
}
func (v chunkedVault) Get(ctx context.Context, origin, slot string) ([]byte, error) {
	base := nativeTarget(origin, slot)
	manifest, err := v.parts.Read(ctx, base+"/manifest")
	if err != nil || len(manifest) == 0 {
		return nil, err
	}
	if len(manifest) > credentialChunkSize {
		return nil, errors.New("Invalid native manifest")
	}
	var info chunkManifest
	d := json.NewDecoder(bytes.NewReader(manifest))
	d.DisallowUnknownFields()
	if d.Decode(&info) != nil || d.Decode(new(any)) != io.EOF || info.Version != 1 || info.Length < 1 || info.Length > 16384 || info.Chunks != (info.Length+credentialChunkSize-1)/credentialChunkSize || len(info.SHA256) != 64 {
		return nil, errors.New("Invalid native manifest")
	}
	data := make([]byte, 0, info.Length)
	for i := 0; i < info.Chunks; i++ {
		part, err := v.parts.Read(ctx, fmt.Sprintf("%s/%d", base, i))
		if err != nil {
			return nil, err
		}
		expected := min(credentialChunkSize, info.Length-len(data))
		if len(part) != expected {
			return nil, errors.New("Incomplete native credential")
		}
		data = append(data, part...)
	}
	hash := sha256.Sum256(data)
	if hex.EncodeToString(hash[:]) != info.SHA256 {
		return nil, errors.New("Native credential integrity mismatch")
	}
	return data, nil
}
func (v chunkedVault) Set(ctx context.Context, origin, slot string, data []byte) error {
	if len(data) == 0 || len(data) > 16384 || ctx.Err() != nil {
		return errNativeWriteNotStarted
	}
	base := nativeTarget(origin, slot)
	chunks := (len(data) + credentialChunkSize - 1) / credentialChunkSize
	for i := 0; i < chunks; i++ {
		if err := v.parts.Write(ctx, fmt.Sprintf("%s/%d", base, i), data[i*credentialChunkSize:min((i+1)*credentialChunkSize, len(data))]); err != nil {
			if i == 0 && errors.Is(err, errNativeWriteNotStarted) {
				return err
			}
			return errors.New("Native chunk write not confirmed")
		}
	}
	hash := sha256.Sum256(data)
	manifest, _ := json.Marshal(chunkManifest{1, len(data), chunks, hex.EncodeToString(hash[:])})
	// Publish the native manifest last. The outer manager still keeps the prior
	// active item until all part writes and this publication are confirmed.
	if err := v.parts.Write(ctx, base+"/manifest", manifest); err != nil {
		return errors.New("Native manifest write not confirmed")
	}
	return nil
}
func (v chunkedVault) Delete(ctx context.Context, origin, slot string) error {
	base := nativeTarget(origin, slot)
	// Delete every possible part even if a partial write never made a manifest.
	for i := 0; i < maxCredentialChunks; i++ {
		target := fmt.Sprintf("%s/%d", base, i)
		if err := v.parts.Delete(ctx, target); err != nil {
			return err
		}
	}
	if err := v.parts.Delete(ctx, base+"/manifest"); err != nil {
		return err
	}
	for i := 0; i <= maxCredentialChunks; i++ {
		target := base + "/manifest"
		if i < maxCredentialChunks {
			target = fmt.Sprintf("%s/%d", base, i)
		}
		if data, err := v.parts.Read(ctx, target); err != nil || len(data) != 0 {
			return errors.New("Native cleanup not confirmed")
		}
	}
	return nil
}
