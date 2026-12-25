package tracking

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestEstimateReaderTokensAtReadBoundaries(t *testing.T) {
	const data = "abcπ€🐝\xff\x80\xf0\x9f"
	for n := 0; n < 4; n++ {
		text := strings.Repeat("x", n) + data
		for split := range len(text) + 1 {
			reader := io.MultiReader(strings.NewReader(text[:split]), strings.NewReader(text[split:]))
			got, err := EstimateReaderTokens(reader)
			if err != nil || got != EstimateTokens(text) {
				t.Fatalf("prefix %d, split %d: got %d, %v, want %d", n, split, got, err, EstimateTokens(text))
			}
		}
	}
	readErr := errors.New("read failed")
	reader := bufio.NewReaderSize(io.MultiReader(strings.NewReader(data), iotest.ErrReader(readErr)), 64*1024)
	if n, err := EstimateReaderTokens(reader); n != 0 || !errors.Is(err, readErr) {
		t.Fatalf("expected read error without a partial count, got %d, %v", n, err)
	}
	if reader.Buffered() != 0 {
		t.Fatalf("left %d bytes buffered after read error", reader.Buffered())
	}
	reader.Reset(strings.NewReader("abc"))
	if n, err := EstimateReaderTokens(reader); err != nil || n != 1 || reader.Buffered() != 0 {
		t.Fatalf("short input: got %d, %v, %d bytes left", n, err, reader.Buffered())
	}
}

func BenchmarkEstimateReaderTokens(b *testing.B) {
	for _, tc := range []struct{ name, line string }{
		{"ASCII", "> Task :app:compileDebugKotlin UP-TO-DATE\n"},
		{"Mixed", "w: /project/main.kt:12:3: Value «hello 🌍» was never used.\n"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			data := bytes.Repeat([]byte(tc.line), (8<<20)/len(tc.line))
			want := EstimateTokens(string(data))
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				n, err := EstimateReaderTokens(bytes.NewReader(data))
				if err != nil || n != want {
					b.Fatalf("got %d, %v, want %d", n, err, want)
				}
			}
		})
	}
}
