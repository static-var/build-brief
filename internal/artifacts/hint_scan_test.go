package artifacts

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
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

func TestOnlyKelvinAndLongSFoldToASCII(t *testing.T) {
	t.Parallel()

	for r := rune(utf8.RuneSelf); r <= unicode.MaxRune; r++ {
		if r == '\u212a' || r == '\u017f' {
			continue
		}
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < utf8.RuneSelf {
				t.Fatalf("unexpected non-ASCII rune U+%04X folds to ASCII U+%04X", r, f)
			}
		}
	}
}

func TestNonASCIIHintFindersMatchPatterns(t *testing.T) {
	t.Parallel()

	samples := []string{
		"Größe: /Users/josé/project/build/libs/app.jar",
		"出力: '/tmp/日本語/app.apk' と build/out.tar.gz",
		"file:///Users/müller/app.xcframework/ios/Core.framework",
		"emoji 🔥 /tmp/🚀/demo.aar:next",
		"invalid utf8 /tmp/\xff\xfe/bad.jar 'q\x80.apk'",
		"relative café/build/libs/app.jar",
		"non-ascii boundary /tmp/app.jaré /tmp/app.jar_x",
	}
	for _, sample := range samples {
		assertHintFindersAgree(t, sample)
	}
}

func FuzzUnicodeHintFinders(f *testing.F) {
	f.Add("Größe: /Users/josé/project/build/libs/app.jar")
	f.Add("'/tmp/日本語/a.apk /tmp/café/b.tar.gz' ../x.klib")
	f.Add("/tmp/\xff/app.jar")
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 256 || strings.Contains(text, "\u212a") || strings.Contains(text, "\u017f") {
			return
		}
		assertHintFindersAgree(t, text)
	})
}

func TestScanHintsFoldsNonASCIILetters(t *testing.T) {
	t.Parallel()

	var got []string
	ScanHints("wrote build/app.ap\u212a and \u212a:/b.jar", 0, 0, func(hint string) { got = append(got, hint) })
	if want := "build/app.ap\u212a|\u212a:/b.jar"; strings.Join(got, "|") != want {
		t.Fatalf("got %q, want %q", strings.Join(got, "|"), want)
	}

	// Test long-s (U+017F) independently without a Kelvin sign so removing the
	// long-s fallback fails this test.
	var longS []string
	ScanHints("wrote build\u017f/app.jar", 0, 0, func(hint string) { longS = append(longS, hint) })
	if want := "build\u017f/app.jar"; strings.Join(longS, "|") != want {
		t.Fatalf("long-s fallback got %q, want %q", strings.Join(longS, "|"), want)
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
