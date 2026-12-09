// Package csvsource reads the warehouse stock export (`баркод;склад;остаток`) and applies
// the validation rules from the design spec.
package csvsource

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Item is one validated stock position ready to send to WB.
type Item struct {
	Line      int
	Barcode   string
	Warehouse string
	Amount    int
}

// Problem describes a line that could not be sent, with its reason.
type Problem struct {
	Line    int
	Barcode string
	Reason  string
}

// Result is a parsed file: sendable items (duplicates per warehouse collapsed, last
// value wins) and the problems found along the way.
type Result struct {
	Items    []Item
	Problems []Problem
	ModTime  time.Time
	Size     int64
	Hash     string // sha256 of the file content, hex
}

// ErrStale is returned when the file is missing or older than maxAge.
var ErrStale = errors.New("exchange file is missing or stale")

// ReadFile reads and parses the file. If the file is missing or older than
// maxAge, it returns ErrStale so the caller can switch to fallback. The hash is
// set whenever the file could be read, also when it is stale, so the caller can
// tell whether the same content was already handled.
func ReadFile(path string, maxAge time.Duration, now time.Time) (Result, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrStale, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Result{}, err
	}
	res, err := Parse(bytes.NewReader(data))
	if err != nil {
		return Result{}, err
	}
	sum := sha256.Sum256(data)
	res.Hash = hex.EncodeToString(sum[:])
	res.Size = int64(len(data))
	res.ModTime = fi.ModTime()
	if now.Sub(fi.ModTime()) > maxAge {
		return res, fmt.Errorf("%w: modified %s", ErrStale, fi.ModTime().Format(time.RFC3339))
	}
	return res, nil
}

// Parse reads the CSV from r. The first line is a header and is skipped.
// Each line is `баркод;склад;остаток`. Lines may have CRLF endings and trailing blanks.
func Parse(r io.Reader) (Result, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)

	var res Result
	index := make(map[string]int) // barcode+warehouse -> position in res.Items
	lineNo := 0
	for sc.Scan() {
		lineNo++
		if lineNo == 1 {
			continue // header
		}
		line := strings.TrimSpace(strings.TrimRight(sc.Text(), "\r"))
		if line == "" {
			continue
		}
		fields := strings.Split(line, ";")
		if len(fields) != 3 {
			res.Problems = append(res.Problems, Problem{Line: lineNo, Reason: "ожидается 3 колонки: баркод;склад;остаток"})
			continue
		}
		barcode := strings.TrimSpace(fields[0])
		warehouse := strings.TrimSpace(fields[1])
		if barcode == "" {
			res.Problems = append(res.Problems, Problem{Line: lineNo, Reason: "пустой баркод"})
			continue
		}
		if warehouse == "" {
			res.Problems = append(res.Problems, Problem{Line: lineNo, Barcode: barcode, Reason: "пустой склад"})
			continue
		}
		amount, err := parseAmount(strings.TrimSpace(fields[2]))
		if err != nil {
			res.Problems = append(res.Problems, Problem{Line: lineNo, Barcode: barcode, Reason: err.Error()})
			continue
		}
		key := warehouse + "\x00" + barcode
		if pos, dup := index[key]; dup {
			res.Items[pos].Amount = amount // last value wins
			continue
		}
		index[key] = len(res.Items)
		res.Items = append(res.Items, Item{Line: lineNo, Barcode: barcode, Warehouse: warehouse, Amount: amount})
	}
	if err := sc.Err(); err != nil {
		return Result{}, err
	}
	return res, nil
}

// parseAmount accepts integers and decimals with '.' or ',' (rounded down).
// Empty, non-numeric (including "н/д") and negative values are errors.
func parseAmount(s string) (int, error) {
	if s == "" {
		return 0, errors.New("пустой остаток")
	}
	s = strings.ReplaceAll(s, ",", ".")
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("остаток не число: %q", s)
	}
	if f < 0 {
		return 0, fmt.Errorf("отрицательный остаток: %v", f)
	}
	return int(math.Floor(f)), nil
}
