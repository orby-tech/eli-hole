// Package client is a minimal typed HTTP client for the EliHole REST API (/api/v1).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Client talks to one EliHole instance (normally the cluster master).
type Client struct {
	endpoint string
	apiKey   string
	http     *http.Client
}

// New returns a client for endpoint (e.g. "http://master:4410").
func New(endpoint, apiKey string, timeout time.Duration) *Client {
	return &Client{
		endpoint: strings.TrimRight(endpoint, "/"),
		apiKey:   apiKey,
		http:     &http.Client{Timeout: timeout},
	}
}

// APIError is a non-2xx response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("elihole API: HTTP %d: %s", e.Status, e.Message)
}

// IsNotFound reports whether err is a 404 from the API.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// IsConflict reports whether err is a 409 from the API.
func IsConflict(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict
}

// Adlist mirrors the API adlist JSON.
type Adlist struct {
	ID            int64   `json:"id"`
	Address       string  `json:"address"`
	Enabled       bool    `json:"enabled"`
	Comment       *string `json:"comment"`
	DomainCount   int64   `json:"domain_count"`
	LastUpdatedAt *string `json:"last_updated_at"`
}

// AdlistInput is the writable part of an adlist. All fields are always sent so
// that unsetting a comment in HCL clears it on the server.
type AdlistInput struct {
	Address string  `json:"address"`
	Enabled bool    `json:"enabled"`
	Comment *string `json:"comment"`
}

// Entry mirrors a blocklist/whitelist entry.
type Entry struct {
	ID      int64   `json:"id"`
	Domain  string  `json:"domain"`
	Type    string  `json:"type"`
	Enabled bool    `json:"enabled"`
	Comment *string `json:"comment"`
	Source  *string `json:"source"`
}

// EntryInput is the writable part of an entry. Source is only honoured on create.
type EntryInput struct {
	Domain  string  `json:"domain"`
	Type    string  `json:"type"`
	Enabled bool    `json:"enabled"`
	Comment *string `json:"comment"`
	Source  string  `json:"source,omitempty"`
}

// List names for entry endpoints.
const (
	Blocklist = "blocklist"
	Whitelist = "whitelist"
)

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		buf, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode >= 300 {
		return &APIError{Status: resp.StatusCode, Message: errorMessage(raw)}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("elihole API: decode %s %s: %w", method, path, err)
	}
	return nil
}

// errorMessage flattens {"error": "..."} and {"errors": {"field": ["msg"]}}.
func errorMessage(raw []byte) string {
	var body struct {
		Error  string              `json:"error"`
		Errors map[string][]string `json:"errors"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return strings.TrimSpace(string(raw))
	}
	if body.Error != "" {
		return body.Error
	}
	if len(body.Errors) > 0 {
		fields := make([]string, 0, len(body.Errors))
		for f := range body.Errors {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		parts := make([]string, 0, len(fields))
		for _, f := range fields {
			parts = append(parts, f+" "+strings.Join(body.Errors[f], ", "))
		}
		return strings.Join(parts, "; ")
	}
	return strings.TrimSpace(string(raw))
}

// --- adlists ---

func (c *Client) CreateAdlist(ctx context.Context, in AdlistInput) (*Adlist, error) {
	var out Adlist
	return &out, c.do(ctx, http.MethodPost, "/api/v1/adlists", in, &out)
}

func (c *Client) GetAdlist(ctx context.Context, id int64) (*Adlist, error) {
	var out Adlist
	return &out, c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/adlists/%d", id), nil, &out)
}

func (c *Client) UpdateAdlist(ctx context.Context, id int64, in AdlistInput) (*Adlist, error) {
	var out Adlist
	return &out, c.do(ctx, http.MethodPatch, fmt.Sprintf("/api/v1/adlists/%d", id), in, &out)
}

func (c *Client) DeleteAdlist(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/adlists/%d", id), nil, nil)
}

// FindAdlistByAddress returns the adlist with this exact address, or a 404 APIError.
func (c *Client) FindAdlistByAddress(ctx context.Context, address string) (*Adlist, error) {
	var out struct {
		Data []Adlist `json:"data"`
	}
	q := url.Values{"address": {address}}
	if err := c.do(ctx, http.MethodGet, "/api/v1/adlists?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 {
		return nil, &APIError{Status: http.StatusNotFound, Message: "no adlist with address " + address}
	}
	return &out.Data[0], nil
}

// --- blocklist / whitelist entries ---

func (c *Client) CreateEntry(ctx context.Context, list string, in EntryInput) (*Entry, error) {
	var out Entry
	return &out, c.do(ctx, http.MethodPost, "/api/v1/"+list, in, &out)
}

func (c *Client) GetEntry(ctx context.Context, list string, id int64) (*Entry, error) {
	var out Entry
	return &out, c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/%s/%d", list, id), nil, &out)
}

func (c *Client) UpdateEntry(ctx context.Context, list string, id int64, in EntryInput) (*Entry, error) {
	var out Entry
	in.Source = "" // server-owned after create
	return &out, c.do(ctx, http.MethodPatch, fmt.Sprintf("/api/v1/%s/%d", list, id), in, &out)
}

func (c *Client) DeleteEntry(ctx context.Context, list string, id int64) error {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/%s/%d", list, id), nil, nil)
}

// FindEntry returns the entry with this exact type and domain, or a 404 APIError.
func (c *Client) FindEntry(ctx context.Context, list, entryType, domain string) (*Entry, error) {
	var out struct {
		Data []Entry `json:"data"`
	}
	q := url.Values{"domain": {domain}, "type": {entryType}}
	if err := c.do(ctx, http.MethodGet, "/api/v1/"+list+"?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 {
		return nil, &APIError{Status: http.StatusNotFound, Message: fmt.Sprintf("no %s %s entry %s", list, entryType, domain)}
	}
	return &out.Data[0], nil
}

// --- local DNS records ---

// LocalRecord mirrors a local DNS record (API field "type" = A | AAAA | CNAME).
type LocalRecord struct {
	ID      int64   `json:"id"`
	Domain  string  `json:"domain"`
	Type    string  `json:"type"`
	Target  string  `json:"target"`
	Enabled bool    `json:"enabled"`
	Comment *string `json:"comment"`
}

// LocalRecordInput is the writable part of a local DNS record. All fields are
// always sent so that unsetting a comment in HCL clears it on the server.
type LocalRecordInput struct {
	Domain  string  `json:"domain"`
	Type    string  `json:"type"`
	Target  string  `json:"target"`
	Enabled bool    `json:"enabled"`
	Comment *string `json:"comment"`
}

const localDNSPath = "/api/v1/local-dns"

func (c *Client) CreateLocalRecord(ctx context.Context, in LocalRecordInput) (*LocalRecord, error) {
	var out LocalRecord
	return &out, c.do(ctx, http.MethodPost, localDNSPath, in, &out)
}

func (c *Client) GetLocalRecord(ctx context.Context, id int64) (*LocalRecord, error) {
	var out LocalRecord
	return &out, c.do(ctx, http.MethodGet, fmt.Sprintf("%s/%d", localDNSPath, id), nil, &out)
}

func (c *Client) UpdateLocalRecord(ctx context.Context, id int64, in LocalRecordInput) (*LocalRecord, error) {
	var out LocalRecord
	return &out, c.do(ctx, http.MethodPatch, fmt.Sprintf("%s/%d", localDNSPath, id), in, &out)
}

func (c *Client) DeleteLocalRecord(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("%s/%d", localDNSPath, id), nil, nil)
}

// FindLocalRecord returns the record with this exact type and domain, or a 404 APIError.
func (c *Client) FindLocalRecord(ctx context.Context, recordType, domain string) (*LocalRecord, error) {
	var out struct {
		Data []LocalRecord `json:"data"`
	}
	q := url.Values{"domain": {domain}, "type": {recordType}}
	if err := c.do(ctx, http.MethodGet, localDNSPath+"?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 {
		return nil, &APIError{Status: http.StatusNotFound, Message: fmt.Sprintf("no local DNS %s record for %s", recordType, domain)}
	}
	return &out.Data[0], nil
}

// --- settings (singleton) ---

// Settings are the replicated DNS settings: ordered upstreams and cache TTL.
type Settings struct {
	Upstreams []string `json:"upstreams"`
	CacheTTL  int64    `json:"cache_ttl"`
}

// SettingsInput is a partial update: nil fields are left unchanged.
type SettingsInput struct {
	Upstreams []string `json:"upstreams,omitempty"`
	CacheTTL  *int64   `json:"cache_ttl,omitempty"`
}

const settingsPath = "/api/v1/settings"

func (c *Client) GetSettings(ctx context.Context) (*Settings, error) {
	var out Settings
	return &out, c.do(ctx, http.MethodGet, settingsPath, nil, &out)
}

func (c *Client) UpdateSettings(ctx context.Context, in SettingsInput) (*Settings, error) {
	var out Settings
	return &out, c.do(ctx, http.MethodPatch, settingsPath, in, &out)
}

// --- cluster nodes (master only) ---

// Node mirrors a cluster node registered on the master. The API never returns
// the node's api_key (write-only).
type Node struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	URL        string  `json:"url"`
	Status     string  `json:"status"`
	LastSeenAt *string `json:"last_seen_at"`
}

// NodeInput is the writable part of a node. All fields are always sent.
type NodeInput struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	APIKey string `json:"api_key"`
}

const nodesPath = "/api/v1/nodes"

func (c *Client) CreateNode(ctx context.Context, in NodeInput) (*Node, error) {
	var out Node
	return &out, c.do(ctx, http.MethodPost, nodesPath, in, &out)
}

func (c *Client) GetNode(ctx context.Context, id int64) (*Node, error) {
	var out Node
	return &out, c.do(ctx, http.MethodGet, fmt.Sprintf("%s/%d", nodesPath, id), nil, &out)
}

func (c *Client) UpdateNode(ctx context.Context, id int64, in NodeInput) (*Node, error) {
	var out Node
	return &out, c.do(ctx, http.MethodPatch, fmt.Sprintf("%s/%d", nodesPath, id), in, &out)
}

func (c *Client) DeleteNode(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("%s/%d", nodesPath, id), nil, nil)
}

// FindNodeByName returns the node with this exact name, or a 404 APIError.
func (c *Client) FindNodeByName(ctx context.Context, name string) (*Node, error) {
	var out struct {
		Data []Node `json:"data"`
	}
	q := url.Values{"name": {name}}
	if err := c.do(ctx, http.MethodGet, nodesPath+"?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 {
		return nil, &APIError{Status: http.StatusNotFound, Message: "no cluster node named " + name}
	}
	return &out.Data[0], nil
}
