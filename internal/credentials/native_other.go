//go:build !darwin && !linux && !windows

package credentials

func nativeVault() Vault { return nil }
