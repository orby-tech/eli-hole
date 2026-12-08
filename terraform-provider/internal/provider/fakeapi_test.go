package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

// fakeAPI is an in-memory stand-in for EliHole's /api/v1, mirroring the server
// rules that affect plans: domains normalized like the server (normalizeDomain), empty comment -> null,
// unique (domain,type) and address, 404 on unknown ids, source set on create only,
// local DNS domains lowercased, settings as a partially-updatable singleton that
// reads upstreams back in canonical form.
type fakeAPI struct {
	mu       sync.Mutex
	key      string
	nextID   int64
	adlists  map[int64]*client.Adlist
	entries  map[string]map[int64]*client.Entry
	records  map[int64]*client.LocalRecord
	settings client.Settings
	// Cluster nodes; the api_key is kept but never returned (write-only).
	nodes    map[int64]*client.Node
	nodeKeys map[int64]string
	role     string // "master" (default), "slave" or "standalone"
}

func newFakeAPI(key string) *httptest.Server {
	return httptest.NewServer(newFake(key))
}

func newFake(key string) *fakeAPI {
	return &fakeAPI{
		key:      key,
		adlists:  map[int64]*client.Adlist{},
		entries:  map[string]map[int64]*client.Entry{client.Blocklist: {}, client.Whitelist: {}},
		records:  map[int64]*client.LocalRecord{},
		settings: client.Settings{Upstreams: []string{"8.8.8.8:53", "8.8.4.4:53"}, CacheTTL: 300},
		nodes:    map[int64]*client.Node{},
		nodeKeys: map[int64]string{},
		role:     "master",
	}
}

var idPath = regexp.MustCompile(`^/api/v1/(adlists|blocklist|whitelist|local-dns)(?:/([^/]+))?$`)

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		writeJSON(w, 401, map[string]any{"error": "unauthorized"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	if r.URL.Path == "/api/v1/settings" {
		f.serveSettings(w, r.Method, body)
		return
	}
	if rawID, ok := strings.CutPrefix(r.URL.Path, "/api/v1/nodes"); ok {
		f.serveNodes(w, r, strings.TrimPrefix(rawID, "/"), body)
		return
	}
	m := idPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	coll, rawID := m[1], m[2]
	if coll == "local-dns" {
		f.serveLocalDNS(w, r, rawID, body)
		return
	}

	if rawID == "" {
		switch r.Method {
		case http.MethodGet:
			f.list(w, coll, r)
		case http.MethodPost:
			f.create(w, coll, body)
		default:
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		}
		return
	}

	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		f.show(w, coll, id)
	case http.MethodPatch:
		f.update(w, coll, id, body)
	case http.MethodDelete:
		f.delete(w, coll, id)
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

func (f *fakeAPI) list(w http.ResponseWriter, coll string, r *http.Request) {
	q := r.URL.Query()
	data := []any{}
	if coll == "adlists" {
		for _, a := range f.adlists {
			if q.Get("address") == "" || q.Get("address") == a.Address {
				data = append(data, a)
			}
		}
	} else {
		for _, e := range f.entries[coll] {
			if (q.Get("domain") == "" || q.Get("domain") == e.Domain) && (q.Get("type") == "" || q.Get("type") == e.Type) {
				data = append(data, e)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"data": data})
}

func (f *fakeAPI) show(w http.ResponseWriter, coll string, id int64) {
	if coll == "adlists" {
		if a, ok := f.adlists[id]; ok {
			writeJSON(w, 200, a)
			return
		}
	} else if e, ok := f.entries[coll][id]; ok {
		writeJSON(w, 200, e)
		return
	}
	writeJSON(w, 404, map[string]any{"error": "not found"})
}

func (f *fakeAPI) create(w http.ResponseWriter, coll string, body map[string]any) {
	f.nextID++
	if coll == "adlists" {
		a := &client.Adlist{ID: f.nextID, Enabled: true}
		if !f.applyAdlist(w, a, body) {
			return
		}
		f.adlists[a.ID] = a
		writeJSON(w, 201, a)
		return
	}
	src := "api"
	if s, ok := body["source"].(string); ok && s != "" {
		src = s
	}
	e := &client.Entry{ID: f.nextID, Type: "exact", Enabled: true, Source: &src}
	if !f.applyEntry(w, coll, e, body) {
		return
	}
	f.entries[coll][e.ID] = e
	writeJSON(w, 201, e)
}

func (f *fakeAPI) update(w http.ResponseWriter, coll string, id int64, body map[string]any) {
	if coll == "adlists" {
		a, ok := f.adlists[id]
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		cp := *a
		if f.applyAdlist(w, &cp, body) {
			*a = cp
			writeJSON(w, 200, a)
		}
		return
	}
	e, ok := f.entries[coll][id]
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	cp := *e
	delete(body, "source")
	if f.applyEntry(w, coll, &cp, body) {
		*e = cp
		writeJSON(w, 200, e)
	}
}

func (f *fakeAPI) delete(w http.ResponseWriter, coll string, id int64) {
	if coll == "adlists" {
		if _, ok := f.adlists[id]; !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		delete(f.adlists, id)
	} else {
		if _, ok := f.entries[coll][id]; !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		delete(f.entries[coll], id)
	}
	w.WriteHeader(204)
}

func (f *fakeAPI) applyAdlist(w http.ResponseWriter, a *client.Adlist, body map[string]any) bool {
	if v, ok := body["address"].(string); ok {
		a.Address = v
	}
	if v, ok := body["enabled"].(bool); ok {
		a.Enabled = v
	}
	if v, ok := body["comment"]; ok {
		a.Comment = commentValue(v)
	}
	if !strings.HasPrefix(a.Address, "http://") && !strings.HasPrefix(a.Address, "https://") {
		writeJSON(w, 422, map[string]any{"errors": map[string][]string{"address": {"must be an HTTP(S) URL"}}})
		return false
	}
	for _, other := range f.adlists {
		if other.ID != a.ID && other.Address == a.Address {
			writeJSON(w, 422, map[string]any{"errors": map[string][]string{"address": {"has already been taken"}}})
			return false
		}
	}
	return true
}

func (f *fakeAPI) applyEntry(w http.ResponseWriter, coll string, e *client.Entry, body map[string]any) bool {
	if v, ok := body["type"].(string); ok {
		e.Type = v
	}
	if v, ok := body["domain"].(string); ok {
		e.Domain = v
	}
	e.Domain = normalizeDomain(e.Domain, e.Type)
	if v, ok := body["enabled"].(bool); ok {
		e.Enabled = v
	}
	if v, ok := body["comment"]; ok {
		e.Comment = commentValue(v)
	}
	if !validEntryType(e.Type) {
		writeJSON(w, 422, map[string]any{"errors": map[string][]string{"type": {"is invalid"}}})
		return false
	}
	for _, other := range f.entries[coll] {
		if other.ID != e.ID && other.Domain == e.Domain && other.Type == e.Type {
			writeJSON(w, 422, map[string]any{"errors": map[string][]string{"domain": {"has already been taken"}}})
			return false
		}
	}
	return true
}

func (f *fakeAPI) serveLocalDNS(w http.ResponseWriter, r *http.Request, rawID string, body map[string]any) {
	if rawID == "" {
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			data := []any{}
			domain := strings.ToLower(strings.TrimSpace(q.Get("domain")))
			for _, rec := range f.records {
				if (domain == "" || domain == rec.Domain) && (q.Get("type") == "" || q.Get("type") == rec.Type) {
					data = append(data, rec)
				}
			}
			writeJSON(w, 200, map[string]any{"data": data})
		case http.MethodPost:
			f.nextID++
			rec := &client.LocalRecord{ID: f.nextID, Type: "A", Enabled: true}
			if f.applyLocalRecord(w, rec, body) {
				f.records[rec.ID] = rec
				writeJSON(w, 201, rec)
			}
		default:
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		}
		return
	}
	id, _ := strconv.ParseInt(rawID, 10, 64)
	rec, ok := f.records[id]
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, rec)
	case http.MethodPatch:
		cp := *rec
		if f.applyLocalRecord(w, &cp, body) {
			*rec = cp
			writeJSON(w, 200, rec)
		}
	case http.MethodDelete:
		delete(f.records, id)
		w.WriteHeader(204)
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

func (f *fakeAPI) applyLocalRecord(w http.ResponseWriter, rec *client.LocalRecord, body map[string]any) bool {
	if v, ok := body["domain"].(string); ok {
		rec.Domain = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := body["type"].(string); ok {
		rec.Type = v
	}
	if v, ok := body["target"].(string); ok {
		rec.Target = v
	}
	if v, ok := body["enabled"].(bool); ok {
		rec.Enabled = v
	}
	if v, ok := body["comment"]; ok {
		rec.Comment = commentValue(v)
	}
	if !validLocalRecordType(rec.Type) {
		writeJSON(w, 422, map[string]any{"errors": map[string][]string{"type": {"is invalid"}}})
		return false
	}
	if msg := localRecordTargetError(rec.Type, rec.Target); msg != "" {
		writeJSON(w, 422, map[string]any{"errors": map[string][]string{"target": {msg}}})
		return false
	}
	for _, other := range f.records {
		if other.ID != rec.ID && other.Domain == rec.Domain && other.Type == rec.Type {
			writeJSON(w, 422, map[string]any{"errors": map[string][]string{"domain": {"has already been taken"}}})
			return false
		}
	}
	return true
}

// serveSettings: GET returns the singleton; PATCH/PUT change the keys present.
// Like the server, loose upstreams ("1.1.1.1") are accepted and read back canonical.
func (f *fakeAPI) serveSettings(w http.ResponseWriter, method string, body map[string]any) {
	switch method {
	case http.MethodGet:
		writeJSON(w, 200, f.settings)
		return
	case http.MethodPatch, http.MethodPut:
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	next := f.settings
	if raw, ok := body["upstreams"]; ok {
		list, _ := raw.([]any)
		if len(list) == 0 {
			writeJSON(w, 422, map[string]any{"errors": map[string][]string{"upstreams": {"must be a non-empty list"}}})
			return
		}
		seen := map[string]bool{}
		next.Upstreams = nil
		for _, item := range list {
			s, _ := item.(string)
			if a, err := netip.ParseAddr(s); err == nil {
				s = netip.AddrPortFrom(a, 53).String()
			}
			ap, err := netip.ParseAddrPort(s)
			if err != nil || ap.Port() == 0 || seen[ap.String()] {
				writeJSON(w, 422, map[string]any{"errors": map[string][]string{"upstreams": {"invalid or duplicate upstream"}}})
				return
			}
			seen[ap.String()] = true
			next.Upstreams = append(next.Upstreams, ap.String())
		}
	}
	if raw, ok := body["cache_ttl"]; ok {
		ttl, isNum := raw.(float64)
		if !isNum || ttl < 0 || ttl != float64(int64(ttl)) {
			writeJSON(w, 422, map[string]any{"errors": map[string][]string{"cache_ttl": {"must be a non-negative integer"}}})
			return
		}
		next.CacheTTL = int64(ttl)
	}
	f.settings = next
	writeJSON(w, 200, f.settings)
}

// serveNodes mirrors /api/v1/nodes: master only (409 elsewhere), unique name
// and url (422), create on a taken name -> 409 with the existing id, api_key
// required but never returned.
func (f *fakeAPI) serveNodes(w http.ResponseWriter, r *http.Request, rawID string, body map[string]any) {
	if f.role != "master" {
		writeJSON(w, 409, map[string]any{"error": "this node is a cluster slave: its config is managed by the master", "master_url": nil})
		return
	}
	if rawID == "" {
		switch r.Method {
		case http.MethodGet:
			name := r.URL.Query().Get("name")
			data := []any{}
			for _, n := range f.nodes {
				if !r.URL.Query().Has("name") || n.Name == name {
					data = append(data, n)
				}
			}
			writeJSON(w, 200, map[string]any{"data": data})
		case http.MethodPost:
			if name, _ := body["name"].(string); name != "" {
				for _, n := range f.nodes {
					if n.Name == name {
						writeJSON(w, 409, map[string]any{"error": fmt.Sprintf("node %q is already registered (id %d) — import it instead of creating it", name, n.ID), "id": n.ID})
						return
					}
				}
			}
			n, key := &client.Node{Status: "pending"}, ""
			if f.applyNode(w, n, &key, body) {
				f.nextID++
				n.ID = f.nextID
				f.nodes[n.ID], f.nodeKeys[n.ID] = n, key
				writeJSON(w, 201, n)
			}
		default:
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		}
		return
	}
	id, _ := strconv.ParseInt(rawID, 10, 64)
	n, ok := f.nodes[id]
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, n)
	case http.MethodPatch:
		cp, key := *n, f.nodeKeys[id]
		if f.applyNode(w, &cp, &key, body) {
			*n, f.nodeKeys[id] = cp, key
			writeJSON(w, 200, n)
		}
	case http.MethodDelete:
		delete(f.nodes, id)
		delete(f.nodeKeys, id)
		w.WriteHeader(204)
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

func (f *fakeAPI) applyNode(w http.ResponseWriter, n *client.Node, key *string, body map[string]any) bool {
	if v, ok := body["name"].(string); ok {
		n.Name = v
	}
	if v, ok := body["url"].(string); ok {
		n.URL = v
	}
	if v, ok := body["api_key"]; ok {
		*key, _ = v.(string)
	}
	errs := map[string][]string{}
	for field, val := range map[string]string{"name": n.Name, "url": n.URL, "api_key": *key} {
		if strings.TrimSpace(val) == "" {
			errs[field] = []string{"can't be blank"}
		}
	}
	if _, blank := errs["url"]; !blank && !httpURL.MatchString(n.URL) {
		errs["url"] = []string{"must be an HTTP(S) URL"}
	}
	for _, other := range f.nodes {
		if other.ID == n.ID {
			continue
		}
		if other.Name == n.Name {
			errs["name"] = []string{"has already been taken"}
		}
		if other.URL == n.URL {
			errs["url"] = []string{"has already been taken"}
		}
	}
	if len(errs) > 0 {
		writeJSON(w, 422, map[string]any{"errors": errs})
		return false
	}
	return true
}

// commentValue mimics Ecto: "" (and null) cast to nil.
func commentValue(v any) *string {
	s, ok := v.(string)
	if !ok || s == "" {
		return nil
	}
	return &s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
