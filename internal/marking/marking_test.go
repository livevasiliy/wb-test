package marking

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"wbsync/internal/wbclient"
)

const (
	codeTS180 = "010206012090049721Jaoe45kPzZJcr93F7DP" // GTIN 02060120900497
	codeTS006 = "010203000626708221abncJwbaNBMxR934Gp6" // GTIN 02030006267082
	codeOther = "010207193263439521L4HAwAtuvqPPX932VqI" // GTIN 02071932634395
)

func writeFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "codes.txt")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadCodesGroupsAndRejects(t *testing.T) {
	path := writeFile(t, codeTS180+"\n"+codeTS006+"\n"+codeTS006+"x\n"+"not a code\n\n")
	c, err := LoadCodes(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.ByGTIN["02060120900497"] != codeTS180 {
		t.Errorf("ByGTIN = %v", c.ByGTIN)
	}
	if len(c.Ambiguous["02030006267082"]) != 2 {
		t.Errorf("same GTIN twice must be ambiguous: %v", c.Ambiguous)
	}
	if !reflect.DeepEqual(c.Invalid, []string{"not a code"}) {
		t.Errorf("Invalid = %v", c.Invalid)
	}
}

func TestBuildPlanMatchesByGTINAndSkipsOthers(t *testing.T) {
	orders := []wbclient.Order{
		{ID: 1, Skus: []string{"2060120900497"}, RequiredMeta: []string{"sgtin"}},
		{ID: 2, Skus: []string{"2057427245857"}, RequiredMeta: []string{"sgtin"}}, // no code
		{ID: 3, Skus: []string{"2099999999999"}, RequiredMeta: nil},               // no sgtin needed
	}
	codes := Codes{ByGTIN: map[string]string{"02060120900497": codeTS180, "02071932634395": codeOther}}
	p := BuildPlan(orders, codes)
	if len(p.Matches) != 1 || p.Matches[0].OrderID != 1 || p.Matches[0].Code != codeTS180 {
		t.Errorf("Matches = %+v", p.Matches)
	}
	if len(p.NoCode) != 1 || p.NoCode[0].ID != 2 {
		t.Errorf("NoCode = %+v", p.NoCode)
	}
	if !reflect.DeepEqual(p.UnusedGTINs, []string{"02071932634395"}) {
		t.Errorf("UnusedGTINs = %v", p.UnusedGTINs)
	}
}

type fakeAPI struct {
	orders   []wbclient.Order
	calls    []string
	attachFn func(id int64) error
}

func (f *fakeAPI) NewOrders(context.Context) ([]wbclient.Order, error) {
	f.calls = append(f.calls, "orders")
	return f.orders, nil
}
func (f *fakeAPI) CreateSupply(_ context.Context, name string) (string, error) {
	f.calls = append(f.calls, "create:"+name)
	return "WB-GI-NEW", nil
}
func (f *fakeAPI) AddOrdersToSupply(_ context.Context, id string, ids []int64) error {
	f.calls = append(f.calls, "add:"+id)
	return nil
}
func (f *fakeAPI) AttachSGTIN(_ context.Context, id int64, _ string) error {
	f.calls = append(f.calls, "attach")
	if f.attachFn != nil {
		return f.attachFn(id)
	}
	return nil
}
func (f *fakeAPI) OrderMetaStatus(context.Context, []int64) ([]wbclient.OrderMeta, error) {
	f.calls = append(f.calls, "meta")
	return nil, nil
}

var sampleOrders = []wbclient.Order{
	{ID: 10, Skus: []string{"2060120900497"}, RequiredMeta: []string{"sgtin"}},
}
var sampleCodes = Codes{ByGTIN: map[string]string{"02060120900497": codeTS180}}

func TestRunDryRunSendsNothing(t *testing.T) {
	api := &fakeAPI{orders: sampleOrders}
	res, err := Run(context.Background(), api, sampleCodes, Options{SupplyName: "n"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(api.calls, []string{"orders"}) {
		t.Errorf("dry run calls = %v", api.calls)
	}
	if len(res.Plan.Matches) != 1 {
		t.Errorf("plan = %+v", res.Plan)
	}
}

func TestRunApplyCreatesSupplyThenAddsThenAttaches(t *testing.T) {
	api := &fakeAPI{orders: sampleOrders}
	res, err := Run(context.Background(), api, sampleCodes, Options{SupplyName: "n", Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"orders", "create:n", "add:WB-GI-NEW", "attach", "meta"}
	if !reflect.DeepEqual(api.calls, want) {
		t.Errorf("calls = %v, want %v", api.calls, want)
	}
	if res.SupplyID != "WB-GI-NEW" || len(res.Attached) != 1 {
		t.Errorf("result = %+v", res)
	}
}

func TestRunApplyUsesExistingSupplyWithoutCreating(t *testing.T) {
	api := &fakeAPI{orders: sampleOrders}
	_, err := Run(context.Background(), api, sampleCodes, Options{SupplyID: "WB-GI-1000664", Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range api.calls {
		if c == "create:" || len(c) > 6 && c[:6] == "create" {
			t.Fatalf("must not create a supply: %v", api.calls)
		}
	}
	if api.calls[1] != "add:WB-GI-1000664" {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestRunApplyNothingToDoDoesNotCreateSupply(t *testing.T) {
	api := &fakeAPI{orders: []wbclient.Order{{ID: 5, Skus: []string{"2099999999999"}, RequiredMeta: []string{"sgtin"}}}}
	_, err := Run(context.Background(), api, sampleCodes, Options{SupplyName: "n", Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(api.calls, []string{"orders"}) {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestRunRecordsFailedAttachAndContinues(t *testing.T) {
	orders := []wbclient.Order{
		{ID: 10, Skus: []string{"2060120900497"}, RequiredMeta: []string{"sgtin"}},
		{ID: 11, Skus: []string{"2030006267082"}, RequiredMeta: []string{"sgtin"}},
	}
	codes := Codes{ByGTIN: map[string]string{"02060120900497": codeTS180, "02030006267082": codeTS006}}
	api := &fakeAPI{orders: orders, attachFn: func(id int64) error {
		if id == 10 {
			return errors.New("409")
		}
		return nil
	}}
	res, err := Run(context.Background(), api, codes, Options{SupplyName: "n", Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Failed[10] != "409" || len(res.Attached) != 1 || res.Attached[0] != 11 {
		t.Errorf("result = attached %v failed %v", res.Attached, res.Failed)
	}
}
