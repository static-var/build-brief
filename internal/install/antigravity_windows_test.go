package install

import (
	"testing"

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
			if err := checkPluginDirectoryACL(sd, user); (err == nil) != tc.safe {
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
	if checkPluginDirectoryACL(sd, user) == nil {
		t.Error("accepted a missing DACL")
	}
	if err := sd.SetDACL(nil, true, false); err != nil {
		t.Fatal(err)
	}
	if checkPluginDirectoryACL(sd, user) == nil {
		t.Error("accepted a null DACL")
	}
}
