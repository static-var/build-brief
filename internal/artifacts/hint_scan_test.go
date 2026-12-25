package artifacts

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

var hintFinderPairs = []struct {
	name          string
	ascii, regexp hintFinder
}{
	{"rooted", asciiHintFinders.rooted, regexpHintFinders.rooted},
	{"relative", asciiHintFinders.relative, regexpHintFinders.relative},
	{"quoted", asciiHintFinders.quoted, regexpHintFinders.quoted},
	{"extension", asciiHintFinders.extension, regexpHintFinders.extension},
}

var hintTokens = []string{
	"file://", "FILE://", "C:", "c:\\", "/", "\\", "./", "../", ".", "..", ":", "'", "\"", "<", ">", " ", "\t", "\n", "\v", ",", ";", "-", "_", "@", "[", "`", "{", "\x00", "\x7f", "0", "a", "Z", "and ", "x", "lib",
	".jar", ".JAR", ".apk", ".tar", ".tar.gz", ".tgz", ".framework", ".xcframework", ".XCFramework", ".klib", ".kexe", ".zip", ".war", ".ear", ".aab", ".aar", ".ja", ".jarx", ".tar.g",
}

func assertHintFindersAgree(t *testing.T, text string) {
	t.Helper()
	for _, finders := range hintFinderPairs {
		for offset := 0; offset <= len(text); offset++ {
			start, end, ok := finders.ascii(text, offset)
			wantStart, wantEnd, wantOK := finders.regexp(text, offset)
			if start != wantStart || end != wantEnd || ok != wantOK {
				t.Fatalf("%s(%q, %d) = %d, %d, %v; pattern gives %d, %d, %v", finders.name, text, offset, start, end, ok, wantStart, wantEnd, wantOK)
			}
		}
	}
}

func TestASCIIHintFindersMatchPatterns(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"file://file:///a.jar", "file://C:/a.jar", "file://x/a.jar", "a/b.tar.gz", "a/b.tar.gzip", "'a.tar.gz'", "'a.tar.gzip'", "'.jar'", "'a.jarx/y'", "'a.jar/'",
		"/a.jar/", "/a.jar//b c", "a/b.jar/c d.apk", "/a'b/c.jar", "a:/b.jar", "/<.jar", "x//.jar", "\"a.jar'b.jar'",
	} {
		assertHintFindersAgree(t, text)
	}
	for _, extension := range hintExtensions {
		for _, format := range []string{"see build/out%s now", "'my out%s'", "/tmp/out%s/", "C:\\out%sx"} {
			assertHintFindersAgree(t, fmt.Sprintf(format, extension))
			assertHintFindersAgree(t, fmt.Sprintf(format, strings.ToUpper(extension)))
		}
	}
	random := rand.New(rand.NewSource(1))
	for i := 0; i < 20_000; i++ {
		var text strings.Builder
		for n := 1 + random.Intn(8); n > 0; n-- {
			text.WriteString(hintTokens[random.Intn(len(hintTokens))])
		}
		assertHintFindersAgree(t, text.String())
	}
}

func FuzzASCIIHintFinders(f *testing.F) {
	f.Add(`Artifacts: "/tmp/first release.jar /tmp/second.apk" and ../x.tar.gz`)
	f.Add(`file://C:\a b\c.xcframework/ios/d.framework:e/f.klib`)
	f.Fuzz(func(t *testing.T, text string) {
		ascii := []byte(text)
		for i := range ascii {
			ascii[i] &= 0x7f
		}
		if len(ascii) <= 256 {
			assertHintFindersAgree(t, string(ascii))
		}
	})
}

func TestScanHintsFoldsNonASCIILetters(t *testing.T) {
	t.Parallel()

	var got []string
	ScanHints("wrote build/app.ap\u212a and \u212a:/b.jar", 0, 0, func(hint string) { got = append(got, hint) })
	if want := "build/app.ap\u212a|\u212a:/b.jar"; strings.Join(got, "|") != want {
		t.Fatalf("got %q, want %q", strings.Join(got, "|"), want)
	}
}

func BenchmarkScanHints(b *testing.B) {
	entry := "/home/ci/.gradle/caches/modules-2/files-2.1/com.example/core/1.0.0/core-1.0.0.jar"
	for _, bench := range []struct{ name, line string }{
		{"no hint", "> Task :app:compileDebugKotlin UP-TO-DATE"},
		{"source path", "w: file:///workspace/app/src/main/kotlin/com/example/File.kt:12:17 'fun foo(): Unit' is deprecated."},
		{"one hint", "Input property 'classpath' file " + entry + " has been added."},
		{"classpath", "-classpath " + strings.Repeat(entry+":", 100)},
		{"non-ASCII", "Größe: " + entry},
	} {
		b.Run(bench.name, func(b *testing.B) {
			b.SetBytes(int64(len(bench.line)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				ScanHints(bench.line, 0, 0, func(string) {})
			}
		})
	}
}
