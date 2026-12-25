package reducer

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJUnitReportConfinement(t *testing.T) {
	for _, mode := range []string{"ordinary", "scoped", "searchable", "scoped-searchable"} {
		t.Run(mode, func(t *testing.T) {
			project := t.TempDir()
			build := filepath.Join(project, "app", "build")
			reports := filepath.Join(build, "test-results", "test")
			sibling := filepath.Join(build, "reports", "local.xml")
			remote := filepath.Join(t.TempDir(), "outside.xml")
			local := filepath.Join(project, "reports", "local.xml")
			for _, path := range []string{sibling, local, remote} {
				writeGeneratedFile(t, path, "<testsuite/>")
			}
			if err := os.MkdirAll(reports, 0755); err != nil {
				t.Fatal(err)
			}
			for name, target := range map[string]string{"local": local, "sibling": filepath.Join("..", "..", "reports", "local.xml"), "external": remote} {
				if err := os.Symlink(target, filepath.Join(reports, "TEST-"+name+".xml")); err != nil {
					t.Skip(err)
				}
			}
			if mode == "searchable" || mode == "scoped-searchable" {
				if err := os.Chmod(build, 0111); err != nil {
					t.Skip(err)
				}
				t.Cleanup(func() { _ = os.Chmod(build, 0755) })
				if _, err := os.ReadDir(build); err == nil {
					t.Skip("directory is still listable")
				}
			}
			inv := analyzeSemanticInvocation([]string{"test"})
			if mode == "scoped" || mode == "scoped-searchable" {
				inv.observeTask("> Task :app:test")
			}
			roots := &checkoutRoot{}
			defer roots.close()
			selection := selectJUnitReportFilesWithRoot(project, time.Now().Add(-time.Minute), false, inv, roots)
			if selection.errorCount != 1 || len(selection.files) != 2 {
				t.Fatalf("want two local reports and one error, got %+v", selection)
			}
			for _, path := range selection.files {
				if filepath.Base(path) == "TEST-external.xml" {
					t.Fatal("selected report outside project")
				}
				if _, _, err := readJUnitReport(selection.rootedFiles[path], new(bytes.Buffer)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestJUnitReportSwapAfterSelection(t *testing.T) {
	for _, scoped := range []bool{false, true} {
		project := t.TempDir()
		report := filepath.Join(project, "app", "build", "test-results", "test", "TEST-Local.xml")
		outside := filepath.Join(t.TempDir(), "other.xml")
		writeGeneratedFile(t, report, "<testsuite/>")
		writeGeneratedFile(t, outside, "<testsuite/>")
		inv := analyzeSemanticInvocation([]string{"test"})
		if scoped {
			inv.observeTask("> Task :app:test UP-TO-DATE")
		}
		roots := &checkoutRoot{}
		defer roots.close()
		sel := selectJUnitReportFilesWithRoot(project, time.Now().Add(time.Hour), true, inv, roots)
		if len(sel.files) != 1 || !sel.reused {
			t.Fatalf("cached selection: %+v", sel)
		}
		if err := os.Remove(report); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, report); err != nil {
			t.Skip(err)
		}
		if _, _, err := readJUnitReport(sel.rootedFiles[report], new(bytes.Buffer)); err == nil {
			t.Errorf("followed swapped report, scoped %v", scoped)
		}
	}
}

func TestJUnitLinkTargetLookupOrder(t *testing.T) {
	project := t.TempDir()
	dir := filepath.Join(project, "app", "build", "test-results", "test")
	writeGeneratedFile(t, filepath.Join(dir, "ordinary.xml"), "<testsuite/>")
	writeGeneratedFile(t, filepath.Join(project, "reports", "actual.xml"), "<testsuite/>")
	for name, target := range map[string]string{
		"TEST-broken.xml": "missing" + string(filepath.Separator) + ".." + string(filepath.Separator) + "ordinary.xml",
		"TEST-chain.xml":  "alias.xml",
		"alias.xml":       filepath.Join(project, "reports", "actual.xml"),
		"TEST-loop.xml":   "TEST-loop.xml",
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skip(err)
		}
	}
	roots := &checkoutRoot{}
	defer roots.close()
	sel := selectJUnitReportFilesWithRoot(project, time.Now().Add(-time.Minute), false, semanticInvocation{}, roots)
	if len(sel.files) != 1 || filepath.Base(sel.files[0]) != "TEST-chain.xml" || sel.errorCount != 2 {
		t.Fatalf("expected exactly one valid link chain: %+v", sel)
	}
	if _, _, err := readJUnitReport(sel.rootedFiles[sel.files[0]], new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
}

func TestJUnitCheckoutRejectsReplacedDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkout")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if root, err := openJUnitCheckout(path, before); err == nil {
		root.Close()
		t.Fatal("opened a different checkout after inspection")
	}
}
