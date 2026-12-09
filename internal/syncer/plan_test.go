package syncer

import (
	"testing"

	"wbsync/internal/wbclient"
)

// Each PUT request goes to one warehouse, so batches never mix warehouses.
func TestNewPlanSplitsBatchesPerWarehouse(t *testing.T) {
	var items []sendItem
	for i := range 3 {
		items = append(items, sendItem{warehouse: 865270, stock: wbclient.Stock{ChrtID: int64(i), Amount: 1}})
	}
	for i := range 2 {
		items = append(items, sendItem{warehouse: 644556, stock: wbclient.Stock{ChrtID: int64(10 + i), Amount: 2}})
	}
	p := newPlan(items, nil, "file", 2)

	if len(p.batches) != 3 {
		t.Fatalf("batches = %d, want 3 (2+1 for the first warehouse, 2 for the second)", len(p.batches))
	}
	wantWH := []int64{865270, 865270, 644556}
	wantLen := []int{2, 1, 2}
	for i, b := range p.batches {
		if b.warehouse != wantWH[i] || len(b.stocks) != wantLen[i] {
			t.Errorf("batch %d = warehouse %d, %d stocks; want %d, %d", i, b.warehouse, len(b.stocks), wantWH[i], wantLen[i])
		}
	}
	if len(p.items) != len(items) {
		t.Errorf("items changed: %d", len(p.items))
	}
}
