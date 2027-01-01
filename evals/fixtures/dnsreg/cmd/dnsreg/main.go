package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"

	"example.com/dnsreg/internal/provider"
	"example.com/dnsreg/internal/reconcile"
	"example.com/dnsreg/internal/registry"
)

func main() {
	if len(os.Args) < 2 {
		fail("команды: serve, sync <zone>, zones import <file>")
	}
	store, err := registry.Open(env("DNSREG_STATE", "/var/lib/dnsreg/state.json"))
	check(err)
	switch os.Args[1] {
	case "serve":
		check(serve(store))
	case "sync":
		check(syncZone(store, os.Args[2:]))
	case "zones":
		if len(os.Args) == 4 && os.Args[2] == "import" {
			check(importZones(store, os.Args[3]))
			return
		}
		fail("zones import <file>")
	default:
		fail("неизвестная команда " + os.Args[1])
	}
}

// importZones — файл зон целиком заменяет список зон реестра.
func importZones(store *registry.Store, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var zones []registry.Zone
	if err := json.Unmarshal(data, &zones); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return store.ReplaceZones(zones)
}

func syncZone(store *registry.Store, args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	check(fs.Parse(args))
	if fs.NArg() != 1 {
		fail("sync <zone>")
	}
	zone := fs.Arg(0)
	cfg, err := provider.FromEnv()
	if err != nil {
		return err
	}
	records, err := store.Records(zone)
	if err != nil {
		return err
	}
	res, err := reconcile.Zone(context.Background(), provider.New(cfg), records, zone)
	if err != nil {
		return err
	}
	fmt.Printf("%s: создано %d, удалено %d\n", zone, res.Created, res.Deleted)
	return nil
}

// serve — API записей сервисов: PUT и DELETE /records.
func serve(store *registry.Store) error {
	http.HandleFunc("/records", func(w http.ResponseWriter, r *http.Request) {
		var rec registry.Record
		if err := json.NewDecoder(r.Body).Decode(&rec); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var err error
		switch r.Method {
		case http.MethodPut:
			err = store.PutRecord(rec)
		case http.MethodDelete:
			err = store.DeleteRecord(rec.Key())
		default:
			http.Error(w, "PUT или DELETE", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	return http.ListenAndServe(env("DNSREG_LISTEN", ":8053"), nil)
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func check(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "dnsreg:", msg)
	os.Exit(1)
}
