package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestHintWalkNativeNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses UTF-16 filenames")
	}
	dir := filepath.Join(t.TempDir(), "Kit.framework")
	sub := "ios-\xff"
	if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
		t.Skipf("filesystem cannot store non-UTF-8 names: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, sub)); err != nil {
		t.Skipf("filesystem cannot look up non-UTF-8 names: %v", err)
	}
	writeFile(t, filepath.Join(dir, sub, "Kit"), "binary")
	h := pinnedWalkHint(t, dir)
	var got []string
	err := h.walkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		got = append(got, path)
		return err
	})
	want := []string{dir, filepath.Join(dir, sub), filepath.Join(dir, sub, "Kit")}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v, want %q", got, err, want)
	}
}

func TestHintWalkRejectsSwappedLink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Kit.framework")
	writeFile(t, filepath.Join(dir, "a", "Kit"), "file")
	writeFile(t, filepath.Join(dir, "b", "Kit"), "other")
	h := pinnedWalkHint(t, dir)
	var got []string
	err := h.walkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			got = append(got, "error")
			return nil
		}
		got = append(got, entry.Name())
		if entry.Name() == "a" {
			if err := os.Rename(path, path+"-old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("b", path); err != nil {
				t.Skip(err)
			}
		}
		return nil
	})
	want := []string{"Kit.framework", "a", "error", "b", "Kit"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v, want %q", got, err, want)
	}
}

func TestBundleWalkRetriesUnverifiedEntries(t *testing.T) {
	for _, change := range []string{"removed", "replaced"} {
		t.Run(change, func(t *testing.T) {
			project := t.TempDir()
			dir := filepath.Join(project, "build", "libs")
			bundle := filepath.Join(dir, "Kit.framework")
			writeFile(t, filepath.Join(dir, "A.jar"), "jar")
			writeFile(t, filepath.Join(bundle, "Kit"), "original")
			c := newArtifactCollector(project)
			c.pinHints()
			defer c.closeHints()

			// The directory listing includes both entries before the first visit.
			walkArtifactEntries(dir, c, []string{bundle}, pinnedWalkHint(t, dir), func(path string, entry fs.DirEntry) error {
				switch entry.Name() {
				case "A.jar":
					if err := os.Rename(bundle, bundle+".old"); err != nil {
						t.Fatal(err)
					}
					if change == "replaced" {
						writeFile(t, filepath.Join(bundle, "Kit"), "new")
					}
				case "Kit.framework":
					t.Error("visited an unverified bundle")
					return fs.SkipDir
				}
				return nil
			})
			if c.metadata.ErrorCount != 1 || c.isHintCoveredExact(bundle) {
				t.Fatalf("expected one failed lookup and a retry, got %+v, coverage %v", c.metadata, c.coveredHints)
			}
			if change == "removed" {
				writeFile(t, filepath.Join(bundle, "Kit"), "new")
			}
			addAvailableHintArtifact(bundle, project, c)
			if len(c.artifacts) != 1 || c.artifacts[0].SizeBytes != 3 {
				t.Fatalf("expected the new bundle on retry, got %+v", c.artifacts)
			}
		})
	}
}

func TestUnreadableBundleRetainsVerifiedEntry(t *testing.T) {
	project := t.TempDir()
	const hint = "build/libs/Kit.framework"
	bundle := filepath.Join(project, hint)
	writeFile(t, filepath.Join(bundle, "Kit"), "binary")
	if err := os.Chmod(bundle, 0); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bundle, 0700) })
	if _, err := os.ReadDir(bundle); !os.IsPermission(err) {
		t.Skip("requires an unreadable bundle")
	}
	got := FindAvailableWithMetadata(project, []string{hint})
	if got.Metadata.ErrorCount != 1 || len(got.Artifacts) != 1 || !containsArtifact(got.Artifacts, "FRAMEWORK", hint) {
		t.Fatalf("expected the verified framework and one read error, got %+v", got)
	}
}

func pinnedWalkHint(t *testing.T, dir string) *directHint {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	info, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	return &directHint{root: root, info: info}
}

func TestHintWalkBoundsOpenDirectories(t *testing.T) {
	fdDir := "/dev/fd"
	if runtime.GOOS == "linux" {
		fdDir = "/proc/self/fd"
	}
	dir := filepath.Join(t.TempDir(), "Kit.framework")
	deep := dir
	for range 64 {
		deep = filepath.Join(deep, "d")
	}
	file := filepath.Join(deep, "Kit")
	writeFile(t, file, "binary")
	h := pinnedWalkHint(t, dir)
	count := func() (int, error) {
		f, err := os.Open(fdDir)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		names, err := f.Readdirnames(-1)
		return len(names), err
	}
	before, err := count()
	if err != nil {
		t.Skip(err)
	}
	found := false
	err = h.walkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path != file {
			return err
		}
		found = true
		now, err := count()
		if err == nil && now > before+8 {
			t.Errorf("kept %d additional descriptors open at depth 64", now-before)
		}
		return err
	})
	if err != nil || !found {
		t.Fatalf("deep file found = %v, err = %v", found, err)
	}
}
