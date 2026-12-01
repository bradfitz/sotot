package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestList(t *testing.T) {
	var pages []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/domains" || r.Header.Get("Authorization") != "Bearer k3y" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"status":"error","code":"UNAUTHENTICATED","message":"Bearer token is missing, invalid, or expired."}`)
			return
		}
		if ua := r.Header.Get("User-Agent"); strings.HasPrefix(ua, "Go-http-client") {
			t.Errorf("User-Agent %q, which Cloudflare blocks", ua)
		}
		if pp := r.URL.Query().Get("per_page"); pp != "50" {
			t.Errorf("per_page = %q", pp)
		}
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		var data string
		switch page {
		case "1":
			data = `{"domain_name":"EXAMPLE.TZ","tld":"TZ","status":"ACTIVE","status_note":null,"registry_statuses":["ok"],"expires_at":"2027-04-29T00:00:00Z","auto_renew":false},
				{"domain_name":"HELD.IO","status":"ACTIVE","registry_statuses":["clientHold"],"expires_at":"2027-01-01T00:00:00Z","auto_renew":true}`
		case "2":
			data = `{"domain_name":"GONE.COM","status":"EXPIRED","status_note":"in redemption","registry_statuses":[],"expires_at":"2026-10-01T00:00:00Z","auto_renew":false}`
		}
		fmt.Fprintf(w, `{"status":"success","code":"OK","message":"","data":[%s],"meta":{"pagination":{"total":3,"current_page":%s,"per_page":50,"total_pages":2}}}`, data, page)
	}))
	defer ts.Close()

	regs, err := (&oneOhOne{apiKey: "k3y", base: ts.URL}).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(regs) != 3 || strings.Join(pages, ",") != "1,2" {
		t.Fatalf("got %d domains from pages %v", len(regs), pages)
	}
	if r := regs[0]; r.Domain != "example.tz" || r.AutoRenew || r.Problem != "" || !r.Expires.Equal(time.Date(2027, 4, 29, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("example.tz: %+v", r)
	}
	if r := regs[1]; r.Problem != "registry status clientHold" || !r.AutoRenew {
		t.Errorf("held.io: %+v", r)
	}
	if r := regs[2]; r.Problem != "status EXPIRED (in redemption)" {
		t.Errorf("gone.com: %+v", r)
	}

	// An expired key says what to do.
	_, err = (&oneOhOne{apiKey: "old", base: ts.URL}).List(context.Background())
	if err == nil || !strings.Contains(err.Error(), "may have expired") {
		t.Errorf("bad key: %v", err)
	}
}
