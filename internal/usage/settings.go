package usage

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/settings"
)

// Settings are the settings a command works on in main: the files, then layers. They refuse a harness no driver
// serves, and allowed-programs of a local file that git tracks or cannot tell about.
func Settings(main string, layers ...settings.Layer) (*settings.Settings, error) {
	personalDir, err := settings.PersonalDir()
	if err != nil {
		return nil, err
	}
	trustLocal := true
	if _, inGit := repo.Root(main); inGit {
		tracked, err := repo.Tracked(main, settings.LocalFileName)
		trustLocal = err == nil && !tracked
	}
	s, err := settings.LoadWithLocalTrust(personalDir, main, trustLocal, layers...)
	if err != nil {
		return nil, err
	}
	var problems []string
	harness := func(where, name string) {
		if !slices.Contains(Drivers(), name) {
			problems = append(problems, fmt.Sprintf("%s: %s is not one of %v", where, name, Drivers()))
		}
	}
	for _, driver := range s.Hooks {
		harness("hooks", driver)
	}
	for name := range s.Limits {
		harness("limits", name)
	}
	for sel, name := range s.Harnesses {
		harness("harnesses."+sel, name)
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return nil, errors.New("settings:\n  " + strings.Join(problems, "\n  "))
	}
	return s, nil
}
