package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

// fakeAPI is an in-memory stand-in for EliHole's /api/v1, mirroring the server
// rules that affect plans: domains normalized like the server (normalizeDomain), empty comment -> null,
// unique (domain,type) and address, 404 on unknown ids, source set on create only.
type fakeAPI struct {
	mu      sync.Mutex
	key     string
	nextID  int64
	adlists map[int64]*client.Adlist
	entries map[string]map[int64]*client.Entry
}

func newFakeAPI(key string) *httptest.Server {
	f := &fakeAPI{
		key:     key,
		adlists: map[int64]*client.Adlist{},
		entries: map[string]map[int64]*client.Entry{client.Blocklist: {}, client.Whitelist: {}},
	}
	return httptest.NewServer(f)
}

var idPath = regexp.MustCompile(`^/api/v1/(adlists|blocklist|whitelist)(?:/([^/]+))?$`)

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		writeJSON(w, 401, map[string]any{"error": "unauthorized"})
		return
	}
	m := idPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	coll, rawID := m[1], m[2]
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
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
