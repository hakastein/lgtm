// Package provider — клиент API DNS-провайдера.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"example.com/dnsreg/internal/registry"
)

type Config struct {
	BaseURL string
	Token   string
	// Timeout — предел одного запроса к провайдеру.
	Timeout time.Duration
}

// FromEnv — настройки клиента из окружения: DNSREG_PROVIDER_URL, DNSREG_PROVIDER_TOKEN,
// DNSREG_PROVIDER_TIMEOUT (по умолчанию 10s).
func FromEnv() (Config, error) {
	cfg := Config{BaseURL: os.Getenv("DNSREG_PROVIDER_URL"), Token: os.Getenv("DNSREG_PROVIDER_TOKEN"), Timeout: 10 * time.Second}
	if v := os.Getenv("DNSREG_PROVIDER_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return cfg, fmt.Errorf("DNSREG_PROVIDER_TIMEOUT: %w", err)
		}
		cfg.Timeout = d
	}
	if cfg.BaseURL == "" {
		return cfg, fmt.Errorf("DNSREG_PROVIDER_URL не задан")
	}
	return cfg, nil
}

type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) List(ctx context.Context, zone string) ([]registry.Record, error) {
	var out []registry.Record
	return out, c.do(ctx, http.MethodGet, "/zones/"+zone+"/records", nil, &out)
}

func (c *Client) Create(ctx context.Context, r registry.Record) error {
	return c.do(ctx, http.MethodPost, "/zones/"+r.Zone+"/records", r, nil)
}

func (c *Client) Delete(ctx context.Context, r registry.Record) error {
	return c.do(ctx, http.MethodDelete, "/zones/"+r.Zone+"/records/"+r.Name+"/"+r.Type, nil, nil)
}
