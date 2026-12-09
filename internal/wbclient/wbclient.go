// Package wbclient talks to the Wildberries seller API and logs every request and
// response in full (the Authorization header is masked).
package wbclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Stock is one position of a stock update request. WB accepts stock by chrtId
// (size ID); uploading by barcode ("sku") is disabled in the sandbox.
type Stock struct {
	ChrtID int64 `json:"chrtId"`
	Amount int   `json:"amount"`
}

// Size links a barcode to the WB size ID that stock is uploaded by.
type Size struct {
	ChrtID int64
	SKU    string
}

// APIError is returned for HTTP status >= 400.
type APIError struct {
	Method string
	URL    string
	Status int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.URL, e.Status, truncate(e.Body, 300))
}

// Client is a WB API client. Its base URLs come from config.
type Client struct {
	token          string
	contentURL     string
	marketplaceURL string
	commonURL      string
	http           *http.Client
	log            *slog.Logger

	gateMu   sync.Mutex
	gateNext time.Time
	gateGap  time.Duration

	rec Recorder

	timeoutMu sync.Mutex
	timeout   time.Duration
}

// SetTimeout sets the timeout of one request. It applies to requests started after the call.
func (c *Client) SetTimeout(d time.Duration) {
	c.timeoutMu.Lock()
	defer c.timeoutMu.Unlock()
	if d <= 0 {
		d = 60 * time.Second
	}
	c.timeout = d
}

func (c *Client) requestTimeout() time.Duration {
	c.timeoutMu.Lock()
	defer c.timeoutMu.Unlock()
	return c.timeout
}

// Record is one request/response pair as shown in the request history.
type Record struct {
	Time       time.Time
	Method     string
	URL        string
	Status     int // 0 when the request failed before a response
	DurationMS int64
	Error      string
	ReqBody    string
	RespBody   string
	// ReqHeaders are the headers sent, with Authorization already masked.
	ReqHeaders map[string]string
	// RespContentType is the Content-Type of the response.
	RespContentType string
}

// Recorder receives every request. It must be safe for concurrent use.
type Recorder interface {
	RecordRequest(Record)
}

// SetRecorder attaches a recorder (nil disables recording).
func (c *Client) SetRecorder(r Recorder) { c.rec = r }

// Throttle limits all requests from this client to rps per second. Zero or
// negative disables the limit. WB sandbox allows about 1 request per second
// for marketplace methods; production allows more (see the WB docs).
func (c *Client) Throttle(rps float64) {
	c.gateMu.Lock()
	defer c.gateMu.Unlock()
	if rps <= 0 {
		c.gateGap = 0
		return
	}
	c.gateGap = time.Duration(float64(time.Second) / rps)
}

// gate blocks until the next request may be sent. Returns false if ctx ends first.
func (c *Client) gate(ctx context.Context) bool {
	c.gateMu.Lock()
	if c.gateGap == 0 {
		c.gateMu.Unlock()
		return ctx.Err() == nil
	}
	now := time.Now()
	at := c.gateNext
	if at.Before(now) {
		at = now
	}
	c.gateNext = at.Add(c.gateGap)
	c.gateMu.Unlock()

	t := time.NewTimer(time.Until(at))
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// New creates a client. logger receives one record per request/response pair.
func New(token, contentURL, marketplaceURL, commonURL string, logger *slog.Logger) *Client {
	return &Client{
		token:          token,
		contentURL:     strings.TrimRight(contentURL, "/"),
		marketplaceURL: strings.TrimRight(marketplaceURL, "/"),
		commonURL:      strings.TrimRight(commonURL, "/"),
		http:           &http.Client{},
		timeout:        60 * time.Second,
		log:            logger,
	}
}

// Ping calls the common-api health endpoint.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, c.commonURL+"/ping", nil)
	return err
}

// CheckMarketplace makes one read-only request to the marketplace API to test
// the token and access. It does not change anything in WB.
func (c *Client) CheckMarketplace(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, c.marketplaceURL+"/api/v3/warehouses", nil)
	return err
}

// ListSizes returns every (chrtId, barcode) pair of every card, following the cursor.
func (c *Client) ListSizes(ctx context.Context) ([]Size, error) {
	const limit = 100
	var sizes []Size
	cursor := map[string]any{"limit": limit}
	for {
		body := map[string]any{
			"settings": map[string]any{
				"cursor": cursor,
				"filter": map[string]any{"withPhoto": -1},
			},
		}
		raw, err := c.do(ctx, http.MethodPost, c.contentURL+"/content/v2/get/cards/list", body)
		if err != nil {
			return nil, err
		}
		var page struct {
			Cards []struct {
				Sizes []struct {
					ChrtID int64    `json:"chrtID"`
					Skus   []string `json:"skus"`
				} `json:"sizes"`
			} `json:"cards"`
			Cursor struct {
				UpdatedAt string `json:"updatedAt"`
				NmID      int64  `json:"nmID"`
				Total     int    `json:"total"`
			} `json:"cursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("decode cards page: %w", err)
		}
		for _, card := range page.Cards {
			for _, size := range card.Sizes {
				for _, sku := range size.Skus {
					sizes = append(sizes, Size{ChrtID: size.ChrtID, SKU: sku})
				}
			}
		}
		if page.Cursor.Total < limit || page.Cursor.NmID == 0 {
			return sizes, nil
		}
		cursor = map[string]any{
			"limit":     limit,
			"updatedAt": page.Cursor.UpdatedAt,
			"nmID":      page.Cursor.NmID,
		}
	}
}

// UpdateStocks sends one batch of stock values to a warehouse.
func (c *Client) UpdateStocks(ctx context.Context, warehouseID int64, stocks []Stock) error {
	// Stock is uploaded by chrtId; see Stock.
	url := c.marketplaceURL + "/api/v3/stocks/" + strconv.FormatInt(warehouseID, 10)
	_, err := c.do(ctx, http.MethodPut, url, map[string]any{"stocks": stocks})
	return err
}

// do performs one request, logs it and returns the response body on success.
func (c *Client) do(ctx context.Context, method, url string, body any) ([]byte, error) {
	var reqBody []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reqBody = b
	}
	if !c.gate(ctx) {
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, c.requestTimeout())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		c.log.Error("request failed", "method", method, "url", url,
			"req_headers", headers(req.Header), "req_body", string(reqBody), "error", err.Error())
		c.record(Record{Time: start, Method: method, URL: url, DurationMS: time.Since(start).Milliseconds(),
			Error: err.Error(), ReqBody: string(reqBody), ReqHeaders: headers(req.Header)})
		return nil, fmt.Errorf("%s %s: %w", method, url, err)
	}
	defer resp.Body.Close()
	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		respBody = append(respBody, []byte("\n<read error: "+readErr.Error()+">")...)
	}

	c.log.Info("request",
		"method", method,
		"url", url,
		"req_headers", headers(req.Header),
		"req_body", string(reqBody),
		"status", resp.StatusCode,
		"resp_headers", headers(resp.Header),
		"resp_body", string(respBody),
		"duration_ms", time.Since(start).Milliseconds(),
	)

	rec := Record{Time: start, Method: method, URL: url, Status: resp.StatusCode,
		DurationMS: time.Since(start).Milliseconds(), ReqBody: string(reqBody), RespBody: string(respBody),
		ReqHeaders: headers(req.Header), RespContentType: resp.Header.Get("Content-Type")}
	if readErr != nil {
		rec.Error = readErr.Error()
	}
	c.record(rec)

	if resp.StatusCode >= 400 {
		return nil, &APIError{Method: method, URL: url, Status: resp.StatusCode, Body: string(respBody)}
	}
	if readErr != nil {
		return nil, fmt.Errorf("read response %s %s: %w", method, url, readErr)
	}
	return respBody, nil
}

func (c *Client) record(r Record) {
	if c.rec != nil {
		c.rec.RecordRequest(r)
	}
}

// headers copies header values into a plain map for logging, masking secrets.
func headers(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		if strings.EqualFold(k, "Authorization") {
			out[k] = "***"
			continue
		}
		out[k] = strings.Join(v, ", ")
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
