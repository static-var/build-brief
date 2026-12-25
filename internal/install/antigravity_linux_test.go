//go:build linux && !android

package install

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestPluginFilesystemTypes(t *testing.T) {
	for _, kind := range []uint32{unix.CIFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC} {
		if !isSMBFilesystem(kind) {
			t.Errorf("accepted SMB filesystem type %#x", kind)
		}
	}
	if isSMBFilesystem(unix.EXT4_SUPER_MAGIC) {
		t.Error("misidentified ext4 as SMB")
	}
}
