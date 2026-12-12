// Package reconcile — сверка зоны у провайдера с реестром.
package reconcile

import (
	"context"

	"example.com/dnsreg/internal/registry"
)

type Provider interface {
	List(ctx context.Context, zone string) ([]registry.Record, error)
	Create(ctx context.Context, r registry.Record) error
	Delete(ctx context.Context, r registry.Record) error
}

type Result struct {
	Created, Deleted int
}

// Zone приводит зону у провайдера к реестру: записи, которых в реестре нет, удаляются,
// записи реестра, которых нет у провайдера, создаются.
func Zone(ctx context.Context, p Provider, want []registry.Record, zone string) (Result, error) {
	var res Result
	have, err := p.List(ctx, zone)
	if err != nil {
		return res, err
	}
	known := map[string]registry.Record{}
	for _, r := range want {
		known[r.Key()] = r
	}
	present := map[string]bool{}
	for _, r := range have {
		present[r.Key()] = true
		if _, ok := known[r.Key()]; !ok {
			if err := p.Delete(ctx, r); err != nil {
				return res, err
			}
			res.Deleted++
		}
	}
	for key, r := range known {
		if !present[key] {
			if err := p.Create(ctx, r); err != nil {
				return res, err
			}
			res.Created++
		}
	}
	return res, nil
}
