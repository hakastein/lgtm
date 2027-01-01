// Package registry — реестр зон и записей сервиса.
package registry

import (
	"encoding/json"
	"errors"
	"os"
	"syscall"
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

// Store — реестр в одном JSON-файле. Его делят serve и команды, поэтому каждая операция
// перечитывает файл под блокировкой.
type Store struct {
	path string
}

func Open(path string) (*Store, error) {
	s := &Store{path: path}
	return s, s.view(func(*state) {})
}

func (s *Store) view(read func(*state)) error {
	return s.locked(syscall.LOCK_SH, func(st *state) (bool, error) {
		read(st)
		return false, nil
	})
}

// update записывает состояние целиком, если change вернула nil.
func (s *Store) update(change func(*state) error) error {
	return s.locked(syscall.LOCK_EX, func(st *state) (bool, error) {
		err := change(st)
		return err == nil, err
	})
}

func (s *Store) locked(mode int, fn func(*state) (save bool, err error)) error {
	lock, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), mode); err != nil {
		return err
	}
	var st state
	data, err := os.ReadFile(s.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(data, &st); err != nil {
			return err
		}
	}
	save, err := fn(&st)
	if err != nil || !save {
		return err
	}
	if data, err = json.MarshalIndent(st, "", "  "); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Zones() ([]Zone, error) {
	var out []Zone
	err := s.view(func(st *state) { out = st.Zones })
	return out, err
}

// ReplaceZones — zones становится полным списком зон; записи исчезнувших зон удаляются.
func (s *Store) ReplaceZones(zones []Zone) error {
	return s.update(func(st *state) error {
		keep := map[string]bool{}
		for _, z := range zones {
			keep[z.Name] = true
		}
		var records []Record
		for _, r := range st.Records {
			if keep[r.Zone] {
				records = append(records, r)
			}
		}
		st.Zones, st.Records = zones, records
		return nil
	})
}

func (s *Store) Records(zone string) ([]Record, error) {
	var out []Record
	err := s.view(func(st *state) {
		for _, r := range st.Records {
			if r.Zone == zone {
				out = append(out, r)
			}
		}
	})
	return out, err
}

// PutRecord — запись сервиса из API: создаёт или заменяет по ключу.
func (s *Store) PutRecord(rec Record) error {
	return s.update(func(st *state) error {
		for i, r := range st.Records {
			if r.Key() == rec.Key() {
				st.Records[i] = rec
				return nil
			}
		}
		st.Records = append(st.Records, rec)
		return nil
	})
}

func (s *Store) DeleteRecord(key string) error {
	return s.update(func(st *state) error {
		for i, r := range st.Records {
			if r.Key() == key {
				st.Records = append(st.Records[:i], st.Records[i+1:]...)
				return nil
			}
		}
		return nil
	})
}
