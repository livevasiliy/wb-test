package wbclient

import (
	"context"
	"io"
	"net/http"
	"testing"
)

// Each marking method must use the documented verb and path, and send the documented body.
func TestMarkingMethodsUseDocumentedVerbsAndPaths(t *testing.T) {
	type call struct{ method, path, body string }
	var calls []call
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.Path, string(b)})
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v3/supplies":
			w.Write([]byte(`{"id":"WB-GI-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/orders/new":
			w.Write([]byte(`{"orders":[{"id":7,"skus":["2060120900497"],"requiredMeta":["sgtin"]}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/marketplace/v3/orders/meta":
			w.Write([]byte(`{"orders":[{"id":7,"metaDetails":[{"key":"sgtin","decision":"pending"}]}]}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	ctx := context.Background()

	orders, err := c.NewOrders(ctx)
	if err != nil || len(orders) != 1 || orders[0].Skus[0] != "2060120900497" {
		t.Fatalf("NewOrders = %+v, %v", orders, err)
	}
	id, err := c.CreateSupply(ctx, "name")
	if err != nil || id != "WB-GI-1" {
		t.Fatalf("CreateSupply = %q, %v", id, err)
	}
	if err := c.AddOrdersToSupply(ctx, id, []int64{7}); err != nil {
		t.Fatal(err)
	}
	if err := c.AttachSGTIN(ctx, 7, "0102..."); err != nil {
		t.Fatal(err)
	}
	meta, err := c.OrderMetaStatus(ctx, []int64{7})
	if err != nil || len(meta) != 1 || meta[0].MetaDetails[0].Decision != "pending" {
		t.Fatalf("OrderMetaStatus = %+v, %v", meta, err)
	}

	want := []struct{ method, path string }{
		{http.MethodGet, "/api/v3/orders/new"},
		{http.MethodPost, "/api/v3/supplies"},
		{http.MethodPatch, "/api/marketplace/v3/supplies/WB-GI-1/orders"},
		{http.MethodPut, "/api/v3/orders/7/meta/sgtin"},
		{http.MethodPost, "/api/marketplace/v3/orders/meta"},
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %d, want %d: %+v", len(calls), len(want), calls)
	}
	for i, w := range want {
		if calls[i].method != w.method || calls[i].path != w.path {
			t.Errorf("call %d = %s %s, want %s %s", i, calls[i].method, calls[i].path, w.method, w.path)
		}
	}
	if calls[3].body != `{"sgtins":["0102..."]}` {
		t.Errorf("sgtin body = %s", calls[3].body)
	}
}

func TestAddOrdersToSupplyRejectsEmptyAndOverLimit(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("no request expected, got %s %s", r.Method, r.URL.Path)
	}))
	if err := c.AddOrdersToSupply(context.Background(), "x", nil); err == nil {
		t.Error("empty list: want error")
	}
	big := make([]int64, 101)
	if err := c.AddOrdersToSupply(context.Background(), "x", big); err == nil {
		t.Error("101 orders: want error")
	}
}
