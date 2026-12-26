package install

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestAntigravityPluginDirectoryACL(t *testing.T) {
	const account = "S-1-5-21-100-200-300-1001"
	user, err := windows.StringToSid(account)
	if err != nil {
		t.Fatal(err)
	}
	const owned = "O:" + account + "D:"
	for _, tc := range []struct {
		name string
		sddl string
		safe bool
	}{
		{"profile", owned + "(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + account + ")", true},
		{"owner rights", "O:BAD:(A;OICIIO;FA;;;CO)(A;;FA;;;OW)", true},
		{"read only", "O:SYD:(D;;FW;;;BU)(A;;FRFX;;;WD)", true},
		{"wrong owner", "O:BUD:(A;;FA;;;SY)", false},
		{"empty DACL", owned, true},
		{"write", owned + "(A;;FW;;;BU)", false},
		{"inherited write", owned + "(A;ID;GW;;;AU)", false},
		{"files only", owned + "(A;OIIO;FA;;;WD)", false},
		{"delete children", owned + "(A;;0x40;;;WD)", false},
		{"change DACL", owned + "(A;;WD;;;BU)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkPluginACL(sd, user, false); (err == nil) != tc.safe {
				t.Fatalf("expected safe=%v, got %v", tc.safe, err)
			}
		})
	}
}

func TestAntigravityRejectsUnrestrictedDirectory(t *testing.T) {
	user, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.NewSecurityDescriptor()
	if err != nil {
		t.Fatal(err)
	}
	if err := sd.SetOwner(user, false); err != nil {
		t.Fatal(err)
	}
	if checkPluginACL(sd, user, false) == nil {
		t.Error("accepted a missing DACL")
	}
	if err := sd.SetDACL(nil, true, false); err != nil {
		t.Fatal(err)
	}
	if checkPluginACL(sd, user, false) == nil {
		t.Error("accepted a null DACL")
	}
}

func TestAntigravityCreatesPrivateFileWithoutInheritance(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// No ACE on this directory applies to files.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir()
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := createPluginFile(root, "staged")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	actual, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := actual.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("unprotected file DACL %s, %v", actual, err)
	}
	acl, _, err := actual.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		t.Fatalf("expected one permission entry, got %s, %v", actual, err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !user.User.Sid.Equals((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
		t.Fatalf("expected an entry for the current user, got %s", actual)
	}
	if _, err := file.WriteString("original"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := createPluginFile(root, "staged"); err == nil {
		other.Close()
		t.Fatal("overwrote the staged file")
	}
	if err := root.Rename("staged", "hooks.json"); err != nil {
		t.Fatal(err)
	}
	if data, err := root.ReadFile("hooks.json"); err != nil || string(data) != "original" {
		t.Fatalf("published file %q, %v", data, err)
	}
}

func TestPluginAncestorPermissions(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		rights string
		safe   bool
	}{
		{"0x06", true},  // create a sibling
		{"0x40", false}, // delete a child
		{"SD", false},   // delete this directory
	} {
		sd, err := windows.SecurityDescriptorFromString("O:SYD:(A;;" + tc.rights + ";;;AU)")
		if err != nil {
			t.Fatal(err)
		}
		if err := checkPluginACL(sd, user.User.Sid, true); (err == nil) != tc.safe {
			t.Fatalf("unexpected result for %s: %v", tc.rights, err)
		}
	}
}
