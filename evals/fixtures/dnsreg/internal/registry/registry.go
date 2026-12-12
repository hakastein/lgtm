// Package registry — реестр зон и записей сервиса.
package registry

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
)

type Zone struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

type Record struct {
	Zone  string `json:"zone"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (r Record) Key() string { return r.Zone + "|" + r.Name + "|" + r.Type }

type state struct {
	Zones   []Zone   `json:"zones"`
	Records []Record `json:"records"`
}

// Store — реестр в одном JSON-файле.
type Store struct {
	path string
	mu   sync.Mutex
	st   state
}

func Open(path string) (*Store, error) {
	s := &Store{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	return s, json.Unmarshal(data, &s.st)
}

func (s *Store) save() error {
	data, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o600)
}

func (s *Store) Zones() []Zone {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Zone(nil), s.st.Zones...)
}

// ReplaceZones — zones становится полным списком зон; записи исчезнувших зон удаляются.
func (s *Store) ReplaceZones(zones []Zone) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := map[string]bool{}
	for _, z := range zones {
		keep[z.Name] = true
	}
	var records []Record
	for _, r := range s.st.Records {
		if keep[r.Zone] {
			records = append(records, r)
		}
	}
	s.st.Zones, s.st.Records = zones, records
	return s.save()
}

func (s *Store) Records(zone string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	for _, r := range s.st.Records {
		if r.Zone == zone {
			out = append(out, r)
		}
	}
	return out
}

// PutRecord — запись сервиса из API: создаёт или заменяет по ключу.
func (s *Store) PutRecord(rec Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.st.Records {
		if r.Key() == rec.Key() {
			s.st.Records[i] = rec
			return s.save()
		}
	}
	s.st.Records = append(s.st.Records, rec)
	return s.save()
}

func (s *Store) DeleteRecord(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.st.Records {
		if r.Key() == key {
			s.st.Records = append(s.st.Records[:i], s.st.Records[i+1:]...)
			return s.save()
		}
	}
	return nil
}
