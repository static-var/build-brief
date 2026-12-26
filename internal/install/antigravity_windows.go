package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func pluginDirectoryInfo(root *os.Root) (os.FileInfo, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return pluginPathInfo(dir, false)
}

func pluginPathInfo(dir *os.File, ancestor bool) (os.FileInfo, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	if err := checkPluginHandle(dir, user.User.Sid, ancestor); err != nil {
		return nil, fmt.Errorf("unsafe plugin path %s: %w", dir.Name(), err)
	}
	return dir.Stat()
}

func createPluginFile(root *os.Root, name string) (*os.File, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return nil, os.ErrInvalid
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	// Give only this user access, even when no directory ACE applies to files.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	child, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attrs := &windows.OBJECT_ATTRIBUTES{
		RootDirectory:      windows.Handle(dir.Fd()),
		ObjectName:         child,
		Attributes:         windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
		SecurityDescriptor: sd,
	}
	attrs.Length = uint32(unsafe.Sizeof(*attrs))
	const options = windows.FILE_NON_DIRECTORY_FILE | windows.FILE_OPEN_REPARSE_POINT | windows.FILE_SYNCHRONOUS_IO_NONALERT
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, windows.FILE_GENERIC_WRITE, attrs, &windows.IO_STATUS_BLOCK{},
		nil, windows.FILE_ATTRIBUTE_NORMAL, 0, windows.FILE_CREATE, options, 0, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: name, Err: err}
	}
	file := os.NewFile(uintptr(handle), name)
	if err := checkPluginHandle(file, user.User.Sid, false); err != nil {
		file.Close()
		root.Remove(name)
		return nil, fmt.Errorf("unsafe plugin file %s: %w", name, err)
	}
	return file, nil
}

func checkPluginHandle(file *os.File, user *windows.SID, ancestor bool) error {
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return checkPluginACL(sd, user, ancestor)
}

func checkPluginACL(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID, ancestor bool) error {
	// The system volume and Program Files can be owned by TrustedInstaller.
	const trustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	trusted := func(sid *windows.SID) bool {
		return sid != nil && (sid.Equals(user) || sid.IsWellKnown(windows.WinLocalSystemSid) ||
			sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) || (ancestor && sid.String() == trustedInstaller))
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if !trusted(owner) {
		return errors.New("untrusted owner")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if dacl == nil {
		return errors.New("null access control list")
	}

	const fileDeleteChild = 0x0040
	modify := windows.ACCESS_MASK(windows.GENERIC_ALL | windows.GENERIC_WRITE | windows.DELETE |
		windows.WRITE_DAC | windows.WRITE_OWNER | windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA |
		windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES | fileDeleteChild)
	if ancestor {
		// The right to create a sibling cannot replace an existing child.
		modify &^= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA
	}
	for i := range dacl.AceCount {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			return err
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE || (ancestor && ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0) {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("unsupported access control entry type %d", ace.Header.AceType)
		}
		if ace.Mask&modify == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !trusted(sid) && !sid.IsWellKnown(windows.WinCreatorOwnerSid) &&
			!sid.IsWellKnown(windows.WinCreatorOwnerRightsSid) {
			return fmt.Errorf("write access granted to %s", sid)
		}
	}
	return nil
}
