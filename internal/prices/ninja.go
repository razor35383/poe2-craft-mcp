// Package prices reads PoE2 currency prices from poe.ninja's documented API
// (https://poe.ninja/docs/api), with an on-disk cache and ETag revalidation.
package prices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/razor35383/poe2-craft-mcp/internal/data"
)

const (
	apiBase  = "https://poe.ninja/poe2/api/economy/"
	priceTTL = 15 * time.Minute
)

// Table holds currency prices for one league.
type Table struct {
	League    string
	FetchedAt time.Time
	// Divine value of one unit, by lower-case currency name.
	Divine map[string]float64
	// Units of exalted / chaos per divine.
	ExPerDiv    float64
	ChaosPerDiv float64
}

// Price returns the value of name in divines.
func (t *Table) Price(name string) (float64, bool) {
	v, ok := t.Divine[strings.ToLower(name)]
	return v, ok
}

// Client fetches and caches prices.
type Client struct {
	mu     sync.Mutex
	tables map[string]*Table
}

// NewClient returns a client with an empty in-memory cache.
func NewClient() *Client { return &Client{tables: map[string]*Table{}} }

type cacheEntry struct {
	ETag string          `json:"etag"`
	Body json.RawMessage `json:"body"`
}

// get fetches an API path, reusing the disk cache within priceTTL and
// revalidating with If-None-Match after that.
func get(ctx context.Context, path string, q url.Values) ([]byte, time.Time, error) {
	dir, err := data.CacheDir()
	if err != nil {
		return nil, time.Time{}, err
	}
	name := strings.NewReplacer("/", "_").Replace(path)
	if len(q) > 0 {
		name += "_" + strings.NewReplacer("&", "_", "=", "-", "+", "_", "%", "").Replace(q.Encode())
	}
	file := filepath.Join(dir, "ninja2_"+name+".json")
	var ce cacheEntry
	st, statErr := os.Stat(file)
	if statErr == nil {
		if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &ce) == nil {
			if time.Since(st.ModTime()) < priceTTL {
				return ce.Body, st.ModTime(), nil
			}
		}
	}
	u := apiBase + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", data.UserAgent())
	if ce.ETag != "" {
		req.Header.Set("If-None-Match", ce.ETag)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if len(ce.Body) > 0 {
			return ce.Body, st.ModTime(), nil
		}
		return nil, time.Time{}, fmt.Errorf("poe.ninja %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	now := time.Now()
	switch resp.StatusCode {
	case http.StatusNotModified:
		_ = os.Chtimes(file, now, now)
		return ce.Body, now, nil
	case http.StatusOK:
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("poe.ninja %s: read body: %w", path, err)
		}
		if !json.Valid(body) {
			return nil, time.Time{}, fmt.Errorf("poe.ninja %s: response is not JSON", path)
		}
		out, _ := json.Marshal(cacheEntry{ETag: resp.Header.Get("ETag"), Body: body})
		_ = os.WriteFile(file, out, 0o644)
		return body, now, nil
	default:
		if len(ce.Body) > 0 {
			return ce.Body, st.ModTime(), nil
		}
		return nil, time.Time{}, fmt.Errorf("poe.ninja %s: %s", path, resp.Status)
	}
}

// League is one entry of the leagues endpoint.
type League struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Leagues lists leagues; the first is the current challenge league.
func (c *Client) Leagues(ctx context.Context) ([]League, error) {
	b, _, err := get(ctx, "leagues", nil)
	if err != nil {
		return nil, err
	}
	var ls []League
	if err := json.Unmarshal(b, &ls); err != nil {
		return nil, fmt.Errorf("leagues: %w", err)
	}
	return ls, nil
}

type exchangeOverview struct {
	Core struct {
		Primary string             `json:"primary"`
		Rates   map[string]float64 `json:"rates"`
	} `json:"core"`
	Lines []struct {
		ID           string  `json:"id"`
		PrimaryValue float64 `json:"primaryValue"`
	} `json:"lines"`
	Items []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"items"`
}

// Currency returns the currency table for league ("" = current league). Its
// core rates give exalted and chaos per divine.
func (c *Client) Currency(ctx context.Context, league string) (*Table, error) {
	return c.overview(ctx, league, "Currency")
}

// Essences returns essence prices for league ("" = current league). Use the
// rates of the Currency table to convert them.
func (c *Client) Essences(ctx context.Context, league string) (*Table, error) {
	return c.overview(ctx, league, "Essences")
}

// overview reads one exchange overview type for league, cached in memory by
// league and type.
func (c *Client) overview(ctx context.Context, league, typ string) (*Table, error) {
	if league == "" {
		ls, err := c.Leagues(ctx)
		if err != nil {
			return nil, err
		}
		if len(ls) == 0 {
			return nil, fmt.Errorf("poe.ninja returned no leagues")
		}
		league = ls[0].ID
	}
	key := league + "|" + typ
	c.mu.Lock()
	if t, ok := c.tables[key]; ok && time.Since(t.FetchedAt) < priceTTL {
		c.mu.Unlock()
		return t, nil
	}
	c.mu.Unlock()

	b, fetched, err := get(ctx, "exchange/current/overview", url.Values{"league": {league}, "type": {typ}})
	if err != nil {
		return nil, err
	}
	t, err := parseOverview(b, league, fetched)
	if errors.Is(err, errNoLines) {
		return nil, fmt.Errorf("poe.ninja has no %s prices for league %q", strings.ToLower(typ), league)
	}
	if err != nil {
		return nil, fmt.Errorf("%s overview: %w", strings.ToLower(typ), err)
	}
	c.mu.Lock()
	c.tables[key] = t
	c.mu.Unlock()
	return t, nil
}

var errNoLines = errors.New("overview has no price lines")

// parseOverview turns an exchange overview body into a price table.
func parseOverview(b []byte, league string, fetched time.Time) (*Table, error) {
	var ov exchangeOverview
	if err := json.Unmarshal(b, &ov); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	if ov.Core.Primary != "" && ov.Core.Primary != "divine" {
		return nil, fmt.Errorf("poe.ninja primary currency is %q, expected divine", ov.Core.Primary)
	}
	names := map[string]string{}
	for _, it := range ov.Items {
		names[it.ID] = it.Name
	}
	t := &Table{
		League: league, FetchedAt: fetched, Divine: map[string]float64{},
		ExPerDiv: ov.Core.Rates["exalted"], ChaosPerDiv: ov.Core.Rates["chaos"],
	}
	for _, l := range ov.Lines {
		if n, ok := names[l.ID]; ok && l.PrimaryValue > 0 {
			t.Divine[strings.ToLower(n)] = l.PrimaryValue
		}
	}
	t.Divine["divine orb"] = 1
	if len(ov.Lines) == 0 {
		return nil, errNoLines
	}
	return t, nil
}
