//go:build windows

package credentials

import "golang.org/x/sys/windows"

func setTestACL(path string, broad bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sddl := "D:P(A;;FA;;;" + user.User.Sid.String() + ")"
	if broad {
		sddl += "(A;;FR;;;WD)"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}
func loosenTestFile(path string) error  { return setTestACL(path, true) }
func restoreTestFile(path string) error { return setTestACL(path, false) }
