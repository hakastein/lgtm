package usage

import (
	"os"
	"os/exec"

	"github.com/hakastein/smith/drivers"
)

// Program is the located executable of a harness driver, or why it was not found.
type Program struct {
	Path string
	Err  error
}

// Caller returns the harness driver and session ID when lgtm runs inside a harness session, or two empty strings.
func Caller() (driver, session string) {
	for _, name := range Drivers() {
		if id := os.Getenv(byName[name].sessionEnv); id != "" {
			return name, id
		}
	}
	return "", ""
}

// FindPrograms looks up the default executable of each harness in PATH.
// Every harness name must be a registered driver; unknown names panic in drivers.Get.
func FindPrograms(harnesses []string) map[string]Program {
	out := make(map[string]Program, len(harnesses))
	for _, name := range harnesses {
		path, err := exec.LookPath(drivers.Get(name).Defaults.Bin)
		if err != nil {
			out[name] = Program{Err: err}
			continue
		}
		out[name] = Program{Path: path}
	}
	return out
}
