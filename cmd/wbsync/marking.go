package main

import (
	"context"
	"fmt"
	"os"

	"wbsync/internal/marking"
	"wbsync/internal/wbclient"
)

// runMarking prints the match plan and, with opts.Apply, runs the supply steps.
func runMarking(ctx context.Context, client *wbclient.Client, codesPath string, opts marking.Options) error {
	codes, err := marking.LoadCodes(codesPath)
	if err != nil {
		return fmt.Errorf("read codes: %w", err)
	}
	res, err := marking.Run(ctx, client, codes, opts)
	if err != nil {
		return err
	}

	p := res.Plan
	fmt.Printf("codes file: %d usable GTIN(s), %d ambiguous, %d invalid line(s)\n",
		len(codes.ByGTIN), len(codes.Ambiguous), len(codes.Invalid))
	fmt.Printf("matches: %d\n", len(p.Matches))
	for _, m := range p.Matches {
		fmt.Printf("  order %d  barcode %s  gtin %s\n", m.OrderID, m.Barcode, m.GTIN)
	}
	for _, o := range p.NoCode {
		fmt.Printf("  NO CODE: order %d  barcode %s — not added, needs a code\n", o.ID, firstSKU(o))
	}
	for _, g := range p.UnusedGTINs {
		fmt.Printf("  unused code for gtin %s — no new task matches it\n", g)
	}
	for g, list := range codes.Ambiguous {
		fmt.Fprintf(os.Stdout, "  ambiguous: gtin %s has %d codes, skipped\n", g, len(list))
	}

	if !opts.Apply {
		fmt.Println("dry run: nothing was sent to WB. Add -marking-apply to apply.")
		return nil
	}
	if len(p.Matches) == 0 {
		fmt.Println("nothing to apply")
		return nil
	}
	fmt.Printf("supply: %s\n", res.SupplyID)
	fmt.Printf("attached: %d, failed: %d\n", len(res.Attached), len(res.Failed))
	for id, reason := range res.Failed {
		fmt.Printf("  FAILED order %d: %s\n", id, reason)
	}
	for _, m := range res.Meta {
		for _, d := range m.MetaDetails {
			fmt.Printf("  check order %d: %s %s\n", m.ID, d.Key, d.Decision)
		}
	}
	return nil
}

func firstSKU(o wbclient.Order) string {
	if len(o.Skus) == 0 {
		return "-"
	}
	return o.Skus[0]
}
