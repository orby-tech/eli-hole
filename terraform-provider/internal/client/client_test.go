package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestErrorMessage(t *testing.T) {
	cases := map[string]string{
		`{"error":"not found"}`: "not found",
		`{"errors":{"type":["is invalid"],"domain":["has already been taken","x"]}}`: "domain has already been taken, x; type is invalid",
		`plain text`: "plain text",
	}
	for in, want := range cases {
		if got := errorMessage([]byte(in)); got != want {
			t.Errorf("errorMessage(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestAuthHeaderAndNotFound(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not found"}`))
	}))
	defer srv.Close()

	c := New(srv.URL+"/", "k", time.Second)
	_, err := c.GetAdlist(context.Background(), 7)
	if !IsNotFound(err) {
		t.Fatalf("want 404 APIError, got %v", err)
	}
	if gotAuth != "Bearer k" {
		t.Errorf("Authorization = %q", gotAuth)
	}
}

func TestUpdateEntryDropsSource(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf, _ := io.ReadAll(r.Body)
		body = string(buf)
		_, _ = w.Write([]byte(`{"id":1,"domain":"a.com","type":"exact","enabled":true}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "k", time.Second)
	in := EntryInput{Domain: "a.com", Type: "exact", Source: "terraform"}
	if _, err := c.UpdateEntry(context.Background(), Blocklist, 1, in); err != nil {
		t.Fatal(err)
	}
	want := `{"domain":"a.com","type":"exact","enabled":false,"comment":null}`
	if body != want {
		t.Errorf("body = %s, want %s", body, want)
	}
}
