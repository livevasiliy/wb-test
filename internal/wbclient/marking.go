package wbclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// Order is one FBS assembly task (сборочное задание) from GET /api/v3/orders/new.
type Order struct {
	ID           int64    `json:"id"`
	Article      string   `json:"article"`
	Skus         []string `json:"skus"`
	CargoType    int      `json:"cargoType"`
	WarehouseID  int64    `json:"warehouseId"`
	RequiredMeta []string `json:"requiredMeta"`
}

// MetaDecision is the WB check result of one marking identifier of an order.
type MetaDecision struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Decision string `json:"decision"`
}

// OrderMeta lists the marking identifiers of one order.
type OrderMeta struct {
	ID          int64          `json:"id"`
	MetaDetails []MetaDecision `json:"metaDetails"`
}

// NewOrders returns the assembly tasks in status new.
func (c *Client) NewOrders(ctx context.Context) ([]Order, error) {
	body, err := c.do(ctx, http.MethodGet, c.marketplaceURL+"/api/v3/orders/new", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Orders []Order `json:"orders"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse orders/new: %w", err)
	}
	return resp.Orders, nil
}

// CreateSupply creates a supply (draft) and returns its ID. The warehouse, packaging
// and shipping date are set later in the seller cabinet.
func (c *Client) CreateSupply(ctx context.Context, name string) (string, error) {
	body, err := c.do(ctx, http.MethodPost, c.marketplaceURL+"/api/v3/supplies", map[string]any{"name": name})
	if err != nil {
		return "", err
	}
	var resp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("parse create supply: %w", err)
	}
	if resp.ID == "" {
		return "", fmt.Errorf("create supply: empty id in response")
	}
	return resp.ID, nil
}

// AddOrdersToSupply adds up to 100 assembly tasks to a supply. WB moves them to
// status confirm (на сборке).
func (c *Client) AddOrdersToSupply(ctx context.Context, supplyID string, orderIDs []int64) error {
	if len(orderIDs) == 0 || len(orderIDs) > 100 {
		return fmt.Errorf("add orders to supply: need 1..100 orders, got %d", len(orderIDs))
	}
	url := c.marketplaceURL + "/api/marketplace/v3/supplies/" + supplyID + "/orders"
	_, err := c.do(ctx, http.MethodPatch, url, map[string]any{"orders": orderIDs})
	return err
}

// AttachSGTIN attaches one Честный знак marking code to an assembly task in status confirm.
func (c *Client) AttachSGTIN(ctx context.Context, orderID int64, sgtin string) error {
	url := c.marketplaceURL + "/api/v3/orders/" + strconv.FormatInt(orderID, 10) + "/meta/sgtin"
	_, err := c.do(ctx, http.MethodPut, url, map[string]any{"sgtins": []string{sgtin}})
	return err
}

// OrderMetaStatus returns the WB check status of the marking identifiers of the orders.
func (c *Client) OrderMetaStatus(ctx context.Context, orderIDs []int64) ([]OrderMeta, error) {
	body, err := c.do(ctx, http.MethodPost, c.marketplaceURL+"/api/marketplace/v3/orders/meta",
		map[string]any{"orders": orderIDs})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Orders []OrderMeta `json:"orders"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse orders/meta: %w", err)
	}
	return resp.Orders, nil
}
