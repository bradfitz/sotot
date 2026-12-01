// Command sotot-101domain is a sotot source watching the domains in a
// 101domain account: expiries that need a manual renewal, upcoming
// automatic renewals, non-active or held domains, and disagreements with
// the registry.
//
// Environment:
//
//	ONEOHONE_API_KEY  a 101domain API key with the domains:read scope, or
//	                  ONEOHONE_API_KEY_FILE naming a file holding it
//	SOTOT_ADDR        this source's address (from "sotot address"), or
//	                  SOTOT_ADDR_FILE naming a file holding it
//
// 101domain API keys expire (after a year at most, as chosen when making
// one); when it does, the dashboard says so. Run with --dry-run to print
// what it would publish without connecting to sotot.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bradfitz/sotot/internal/domainwatch"
)

func main() {
	domainwatch.Main(func() (domainwatch.Registrar, error) {
		key, err := domainwatch.Secret("ONEOHONE_API_KEY")
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, errors.New("set $ONEOHONE_API_KEY (or $ONEOHONE_API_KEY_FILE) to a 101domain API key with the domains:read scope")
		}
		return &oneOhOne{apiKey: key}, nil
	})
}

// oneOhOne lists domains with the 101domain REST API and a bearer API key.
type oneOhOne struct {
	apiKey string
	base   string // API base URL; "https://api.101domain.com" if empty
}

func (o *oneOhOne) Name() string { return "101domain" }

// perPage is the API's largest page size.
const perPage = 50

func (o *oneOhOne) List(ctx context.Context) ([]domainwatch.Registration, error) {
	base := o.base
	if base == "" {
		base = "https://api.101domain.com"
	}
	var regs []domainwatch.Registration
	for page := 1; ; page++ {
		q := url.Values{"page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(perPage)}}
		req, err := http.NewRequestWithContext(ctx, "GET", base+"/v1/domains?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
		req.Header.Set("Accept", "application/json")
		// Cloudflare, in front of the API, refuses Go's default User-Agent
		// with a browser challenge.
		req.Header.Set("User-Agent", "sotot-101domain (+https://github.com/bradfitz/sotot)")
		res, err := domainwatch.HTTPClient.Do(req)
		if err != nil {
			return nil, err
		}
		unauthorized := res.StatusCode == http.StatusUnauthorized
		b, err := domainwatch.ReadBody(res)
		if err != nil {
			if unauthorized {
				return nil, fmt.Errorf("101domain: %w (the API key may have expired; make a new one with the domains:read scope under My Account > Developer Tools)", err)
			}
			return nil, fmt.Errorf("101domain: %w", err)
		}
		var resp struct {
			Status  string `json:"status"`
			Message string `json:"message"`
			Data    []struct {
				DomainName       string   `json:"domain_name"` // upper case
				Status           string   `json:"status"`      // "ACTIVE", ...
				StatusNote       string   `json:"status_note"`
				RegistryStatuses []string `json:"registry_statuses"` // EPP statuses, like "ok"
				ExpiresAt        string   `json:"expires_at"`        // RFC 3339
				AutoRenew        bool     `json:"auto_renew"`
			} `json:"data"`
			Meta struct {
				Pagination struct {
					TotalPages int `json:"total_pages"`
				} `json:"pagination"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(b, &resp); err != nil {
			return nil, fmt.Errorf("101domain: decoding domain list: %w", err)
		}
		if resp.Status != "success" {
			return nil, fmt.Errorf("101domain: %s: %s", resp.Status, resp.Message)
		}
		for _, d := range resp.Data {
			name := strings.ToLower(d.DomainName)
			r := domainwatch.Registration{
				Domain:    name,
				AutoRenew: d.AutoRenew,
				URL:       "https://my.101domain.com/",
			}
			if t, err := time.Parse(time.RFC3339, d.ExpiresAt); err == nil {
				r.Expires = t
			}
			switch {
			case d.Status != "" && !strings.EqualFold(d.Status, "ACTIVE"):
				r.Problem = "status " + d.Status
				if d.StatusNote != "" {
					r.Problem += " (" + d.StatusNote + ")"
				}
			case slices.ContainsFunc(d.RegistryStatuses, isHold):
				r.Problem = "registry status " + strings.Join(d.RegistryStatuses, ", ")
			}
			regs = append(regs, r)
		}
		if page >= resp.Meta.Pagination.TotalPages || len(resp.Data) == 0 {
			return regs, nil
		}
	}
}

// isHold reports whether an EPP status takes the domain out of DNS.
func isHold(status string) bool {
	return strings.HasSuffix(strings.ToLower(status), "hold")
}
