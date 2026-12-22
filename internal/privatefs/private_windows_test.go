//go:build windows

package privatefs

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsPrivateFileAndDirectoryACL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(dir)
	if err != nil || !Protected(info, dir, true) {
		t.Fatal("Private directory ACL not verified", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := CreateExclusive(root, "owned")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !ProtectedFile(f, false) {
		t.Fatal("Opened descriptor is not private")
	}
	sid, err := userSID()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + sid.String() + ")(A;;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(filepath.Join(dir, "owned"), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if ProtectedFile(f, false) {
		t.Fatal("Accepted a file readable by another principal")
	}
}

func TestWindowsRejectsHardlinksAndUnprotectedDACL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := CreateExclusive(root, "owned")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Link(filepath.Join(dir, "owned"), filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if ProtectedFile(f, false) {
		t.Fatal("Accepted a multiply linked credential")
	}
	if err := os.Remove(filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	sd, err := descriptor()
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(filepath.Join(dir, "owned"), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if ProtectedFile(f, false) {
		t.Fatal("Accepted a DACL with inheritance enabled")
	}
}
