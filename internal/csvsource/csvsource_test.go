package csvsource

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseRules(t *testing.T) {
	in := "баркод;остаток\r\n" +
		"2011014104507;250\r\n" +
		"2098910072666;12,5\r\n" + // decimal comma, rounded down
		"2042656865389;\r\n" + // empty
		"2032208484830;н/д\r\n" + // not a number
		"2057796708311;-1\r\n" + // negative
		"2025114028366;10\r\n" +
		"2025114028366;7\r\n" + // duplicate, last wins
		"no-separator\r\n" +
		"\r\n" +
		";5\r\n" // empty barcode

	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]int{
		"2011014104507": 250,
		"2098910072666": 12,
		"2025114028366": 7,
	}
	if len(res.Items) != len(want) {
		t.Fatalf("items = %d, want %d: %+v", len(res.Items), len(want), res.Items)
	}
	for _, it := range res.Items {
		if want[it.Barcode] != it.Amount {
			t.Errorf("barcode %s amount = %d, want %d", it.Barcode, it.Amount, want[it.Barcode])
		}
	}

	if len(res.Problems) != 5 {
		t.Fatalf("problems = %d, want 5: %+v", len(res.Problems), res.Problems)
	}
	if res.Problems[0].Line != 4 || res.Problems[0].Barcode != "2042656865389" {
		t.Errorf("first problem = %+v, want empty value on line 4", res.Problems[0])
	}
}

func TestReadFileStale(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stocks.csv")
	if err := os.WriteFile(path, []byte("баркод;остаток\n1;1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	_, err := ReadFile(path, time.Hour, time.Now())
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v, want ErrStale", err)
	}
}

func TestReadFileMissing(t *testing.T) {
	_, err := ReadFile(filepath.Join(t.TempDir(), "nope.csv"), time.Hour, time.Now())
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v, want ErrStale", err)
	}
}

func TestReadFileFresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stocks.csv")
	if err := os.WriteFile(path, []byte("баркод;остаток\n1;3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := ReadFile(path, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Amount != 3 {
		t.Fatalf("items = %+v", res.Items)
	}
}
