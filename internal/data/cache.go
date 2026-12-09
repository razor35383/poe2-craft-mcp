// Package data loads PoE2 game data (RePoE fork) and keeps a disk cache.
package data

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// UserAgent is sent with every outgoing request. Set POE2_CRAFT_CONTACT to add
// a contact (e.g. an email or a GitHub handle), as poe.ninja asks clients to.
func UserAgent() string {
	ua := "poe2-craft-mcp/0.1"
	if c := os.Getenv("POE2_CRAFT_CONTACT"); c != "" {
		ua += " (contact: " + c + ")"
	}
	return ua
}

// CacheDir returns ~/.cache/poe2-craft-mcp (or the OS equivalent), creating it.
func CacheDir() (string, error) {
	dir := os.Getenv("POE2_CRAFT_CACHE")
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("user cache dir: %w", err)
		}
		dir = filepath.Join(base, "poe2-craft-mcp")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create cache dir: %w", err)
	}
	return dir, nil
}

// FetchCached returns the body of url, served from cacheFile when it is
// younger than ttl. When the network fails a stale copy is used instead.
// It reports the time the returned copy was fetched.
func FetchCached(ctx context.Context, url, cacheFile string, ttl time.Duration) ([]byte, time.Time, error) {
	if st, err := os.Stat(cacheFile); err == nil && time.Since(st.ModTime()) < ttl {
		b, err := os.ReadFile(cacheFile)
		if err == nil {
			return b, st.ModTime(), nil
		}
	}
	b, err := httpGet(ctx, url)
	if err != nil {
		if st, serr := os.Stat(cacheFile); serr == nil {
			if old, rerr := os.ReadFile(cacheFile); rerr == nil {
				return old, st.ModTime(), nil
			}
		}
		return nil, time.Time{}, err
	}
	tmp := cacheFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err == nil {
		_ = os.Rename(tmp, cacheFile)
	}
	return b, time.Now(), nil
}

func httpGet(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build request %s: %w", url, err)
	}
	req.Header.Set("User-Agent", UserAgent())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	return b, nil
}
