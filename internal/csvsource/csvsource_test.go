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
	in := "баркод;склад;остаток\r\n" +
		"2011014104507;Основной;250\r\n" +
		"2098910072666;Основной;12,5\r\n" + // decimal comma, rounded down
		"2042656865389;Основной;\r\n" + // empty
		"2032208484830;Основной;н/д\r\n" + // not a number
		"2057796708311;Основной;-1\r\n" + // negative
		"2025114028366;Основной;10\r\n" +
		"2025114028366;Основной;7\r\n" + // duplicate in same warehouse, last wins
		"2025114028366;Люберцы;4\r\n" + // same barcode in another warehouse is kept
		"no-separator\r\n" + // wrong column count
		"\r\n" +
		";Основной;5\r\n" + // empty barcode
		"2011014104508;;5\r\n" // empty warehouse

	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]int{
		"Основной/2011014104507": 250,
		"Основной/2098910072666": 12,
		"Основной/2025114028366": 7,
		"Люберцы/2025114028366":  4,
	}
	if len(res.Items) != len(want) {
		t.Fatalf("items = %d, want %d: %+v", len(res.Items), len(want), res.Items)
	}
	for _, it := range res.Items {
		key := it.Warehouse + "/" + it.Barcode
		if want[key] != it.Amount {
			t.Errorf("%s amount = %d, want %d", key, it.Amount, want[key])
		}
	}

	if len(res.Problems) != 6 {
		t.Fatalf("problems = %d, want 6: %+v", len(res.Problems), res.Problems)
	}
	if res.Problems[0].Line != 4 || res.Problems[0].Barcode != "2042656865389" {
		t.Errorf("first problem = %+v, want empty value on line 4", res.Problems[0])
	}
}

func TestParseWrongColumnCount(t *testing.T) {
	// Old two-column format must not be sent silently.
	res, err := Parse(strings.NewReader("баркод;остаток\n2011014104507;250\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 || len(res.Problems) != 1 {
		t.Fatalf("items = %+v, problems = %+v", res.Items, res.Problems)
	}
}

func TestReadFileStale(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stocks.csv")
	if err := os.WriteFile(path, []byte("баркод;склад;остаток\n1;Основной;1\n"), 0o644); err != nil {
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
	if err := os.WriteFile(path, []byte("баркод;склад;остаток\n1;Основной;3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := ReadFile(path, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Amount != 3 || res.Items[0].Warehouse != "Основной" {
		t.Fatalf("items = %+v", res.Items)
	}
}
