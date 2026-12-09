// Package marking attaches Честный знак marking codes to FBS assembly tasks:
// it matches codes from a file to new tasks by GTIN, adds the matched tasks to a
// supply (which moves them to confirm) and then attaches the codes.
package marking

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"wbsync/internal/wbclient"
)

// codeRe matches a GS1 DataMatrix string: 01 + GTIN (14 digits) + 21 + serial.
var codeRe = regexp.MustCompile(`^01(\d{14})21(\S+)$`)

// API is the part of wbclient that the flow uses. It is an interface so the flow can be tested.
type API interface {
	NewOrders(ctx context.Context) ([]wbclient.Order, error)
	CreateSupply(ctx context.Context, name string) (string, error)
	AddOrdersToSupply(ctx context.Context, supplyID string, orderIDs []int64) error
	AttachSGTIN(ctx context.Context, orderID int64, sgtin string) error
	OrderMetaStatus(ctx context.Context, orderIDs []int64) ([]wbclient.OrderMeta, error)
}

// Codes is the content of the codes file, grouped by GTIN.
type Codes struct {
	ByGTIN    map[string]string   // GTIN -> the single code for it
	Ambiguous map[string][]string // GTIN -> several codes; such GTINs are not used
	Invalid   []string            // lines that are not GS1 DataMatrix codes
}

// LoadCodes reads the codes file: one code per line.
func LoadCodes(path string) (Codes, error) {
	f, err := os.Open(path)
	if err != nil {
		return Codes{}, err
	}
	defer f.Close()

	c := Codes{ByGTIN: map[string]string{}, Ambiguous: map[string][]string{}}
	seen := map[string][]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		m := codeRe.FindStringSubmatch(line)
		if m == nil {
			c.Invalid = append(c.Invalid, line)
			continue
		}
		seen[m[1]] = append(seen[m[1]], line)
	}
	if err := sc.Err(); err != nil {
		return Codes{}, err
	}
	for gtin, list := range seen {
		if len(list) == 1 {
			c.ByGTIN[gtin] = list[0]
		} else {
			c.Ambiguous[gtin] = list
		}
	}
	return c, nil
}

// Match is one assembly task with its marking code.
type Match struct {
	OrderID int64
	Barcode string
	GTIN    string
	Code    string
}

// Plan is what the flow would do, before anything is sent to WB.
type Plan struct {
	Matches     []Match
	NoCode      []wbclient.Order // new tasks that need a code but have no matching one
	UnusedGTINs []string         // GTINs in the file that matched no new task
}

// BuildPlan matches new tasks that require sgtin with codes by GTIN.
// The GTIN of a task is "0" + its barcode (13-digit EAN).
func BuildPlan(orders []wbclient.Order, codes Codes) Plan {
	var p Plan
	used := map[string]bool{}
	for _, o := range orders {
		if !requiresSGTIN(o) || len(o.Skus) == 0 {
			continue
		}
		barcode := o.Skus[0]
		gtin := "0" + barcode
		code, ok := codes.ByGTIN[gtin]
		if !ok {
			p.NoCode = append(p.NoCode, o)
			continue
		}
		used[gtin] = true
		p.Matches = append(p.Matches, Match{OrderID: o.ID, Barcode: barcode, GTIN: gtin, Code: code})
	}
	for gtin := range codes.ByGTIN {
		if !used[gtin] {
			p.UnusedGTINs = append(p.UnusedGTINs, gtin)
		}
	}
	sort.Strings(p.UnusedGTINs)
	return p
}

func requiresSGTIN(o wbclient.Order) bool {
	for _, m := range o.RequiredMeta {
		if m == "sgtin" {
			return true
		}
	}
	return false
}

// Options control one run.
type Options struct {
	SupplyName string // used when a new supply is created
	SupplyID   string // if set, add the tasks to this existing supply instead of creating one
	Apply      bool   // false: only build the plan
}

// Result is what Run did.
type Result struct {
	Plan     Plan
	SupplyID string
	Attached []int64
	Failed   map[int64]string // order ID -> error text for codes that WB did not accept
	Meta     []wbclient.OrderMeta
}

// Run builds the plan and, when opts.Apply is set, creates or uses the supply,
// adds the matched tasks to it, attaches the codes and asks WB for their check status.
func Run(ctx context.Context, api API, codes Codes, opts Options) (Result, error) {
	orders, err := api.NewOrders(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("list new orders: %w", err)
	}
	res := Result{Plan: BuildPlan(orders, codes), Failed: map[int64]string{}}
	if !opts.Apply || len(res.Plan.Matches) == 0 {
		return res, nil
	}
	if len(res.Plan.Matches) > 100 {
		return res, fmt.Errorf("%d matches: a supply takes at most 100 tasks per request", len(res.Plan.Matches))
	}

	ids := make([]int64, 0, len(res.Plan.Matches))
	for _, m := range res.Plan.Matches {
		ids = append(ids, m.OrderID)
	}

	supplyID := opts.SupplyID
	if supplyID == "" {
		if supplyID, err = api.CreateSupply(ctx, opts.SupplyName); err != nil {
			return res, fmt.Errorf("create supply: %w", err)
		}
	}
	res.SupplyID = supplyID

	if err := api.AddOrdersToSupply(ctx, supplyID, ids); err != nil {
		return res, fmt.Errorf("add orders to supply %s: %w", supplyID, err)
	}

	for _, m := range res.Plan.Matches {
		if err := api.AttachSGTIN(ctx, m.OrderID, m.Code); err != nil {
			res.Failed[m.OrderID] = err.Error()
			continue
		}
		res.Attached = append(res.Attached, m.OrderID)
	}

	meta, err := api.OrderMetaStatus(ctx, ids)
	if err != nil {
		return res, fmt.Errorf("check marking status: %w", err)
	}
	res.Meta = meta
	return res, nil
}
