package usage

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hakastein/smith/prices"

	"github.com/hakastein/lgtm/internal/settings"
)

const priceListAge = 24 * time.Hour

func Catalog(s *settings.Settings) (prices.Catalog, error) {
	source := s.Prices
	if !strings.HasPrefix(source, "https://") && !strings.HasPrefix(source, "http://") {
		return prices.Load(settings.ExpandHome(source))
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(dir, "lgtm", "prices.json")
	if info, err := os.Stat(cache); err == nil && time.Since(info.ModTime()) < priceListAge {
		return prices.Load(cache)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	data, err := prices.Fetch(ctx, http.DefaultClient, source)
	if err != nil {
		return nil, err
	}
	catalog, err := prices.Parse(data)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return nil, err
	}
	tmp := cache + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return nil, err
	}
	return catalog, os.Rename(tmp, cache)
}
