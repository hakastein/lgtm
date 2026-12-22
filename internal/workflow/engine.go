package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing/fstest"

	"github.com/hakastein/cliche"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/settings"
)

//go:embed sdk/*
var embeddedSDK embed.FS

const driverFile = "__lgtm_driver__.js"
const driverSource = `module.exports = (entry, op, arg) => require("lgtm").__dispatch(require("./" + entry), op, arg);`

func sdkFS() fs.FS {
	sub, err := fs.Sub(embeddedSDK, "sdk")
	if err != nil {
		panic(err)
	}
	return sub
}

// driverFS overlays the synthetic driver file onto a workflow fs.FS and optionally records every module read.
type driverFS struct {
	base     fs.FS
	mu       sync.Mutex
	recorded map[string]string
}

func (d *driverFS) Open(name string) (fs.File, error) {
	if name == driverFile {
		return fstest.MapFS{driverFile: &fstest.MapFile{Data: []byte(driverSource)}}.Open(name)
	}
	return d.base.Open(name)
}

func (d *driverFS) ReadFile(name string) ([]byte, error) {
	if name == driverFile {
		return []byte(driverSource), nil
	}
	data, err := fs.ReadFile(d.base, name)
	if err != nil {
		return nil, err
	}
	if d.recorded != nil {
		d.mu.Lock()
		d.recorded[path.Clean(name)] = string(data)
		d.mu.Unlock()
	}
	return data, nil
}

type hostHooks struct {
	entryDisplay string
}

func makeHostModule() *cliche.Object {
	checkRoleOrSlot := cliche.Func(func(_ context.Context, args ...any) (any, error) {
		if len(args) < 2 {
			return "missing name", nil
		}
		kind, _ := args[0].(string)
		name, _ := args[1].(string)
		if err := rundir.Segment(name); err != nil {
			return fmt.Sprintf("%s %v", kind, err), nil
		}
		if strings.HasSuffix(name, ".md") {
			return fmt.Sprintf("%s %q must not end in .md", kind, name), nil
		}
		if name == "default" {
			return fmt.Sprintf(`%s name "default" is reserved`, kind), nil
		}
		return "", nil
	})
	checkSegment := cliche.Func(func(_ context.Context, args ...any) (any, error) {
		if len(args) < 2 {
			return "missing name", nil
		}
		kind, _ := args[0].(string)
		name, _ := args[1].(string)
		if err := rundir.Segment(name); err != nil {
			return fmt.Sprintf("%s %v", kind, err), nil
		}
		return "", nil
	})
	checkStep := cliche.Func(func(_ context.Context, args ...any) (any, error) {
		if len(args) < 1 {
			return "missing step name", nil
		}
		name, _ := args[0].(string)
		if err := rundir.Step(name); err != nil {
			return fmt.Sprintf("step %v", err), nil
		}
		return "", nil
	})
	place := cliche.Func(func(ctx context.Context, _ ...any) (any, error) {
		file, line, _ := cliche.Place(ctx)
		if file == "" || isDriverPath(file) {
			return "", nil
		}
		file = stripSourcePrefix(file)
		if line > 0 {
			return fmt.Sprintf("%s:%d", file, line), nil
		}
		return file, nil
	})
	return cliche.NewObject(
		[]string{"checkRoleOrSlot", "checkSegment", "checkStep", "place"},
		[]any{checkRoleOrSlot, checkSegment, checkStep, place},
	)
}

func isDriverPath(file string) bool {
	return file == driverFile || strings.HasSuffix(file, ":"+driverFile) || strings.HasSuffix(file, "/"+driverFile) || strings.HasSuffix(file, `\`+driverFile)
}

func stripSourcePrefix(file string) string {
	if rest, ok := strings.CutPrefix(file, "workflow:"); ok {
		return rest
	}
	return file
}

func rewriteDriverError(err error, entryDisplay string) error {
	if err == nil {
		return nil
	}
	var se *cliche.ScriptError
	if errors.As(err, &se) {
		out := *se
		out.File = stripSourcePrefix(out.File)
		if out.File == "" || isDriverPath(out.File) {
			out.File = entryDisplay
			out.Line = 0
			out.Column = 0
		}
		return &out
	}
	return err
}

func callDriver(ctx context.Context, fsys fs.FS, entry, entryDisplay, op string, arg any, hooks hostHooks) (string, map[string]string, error) {
	dfs := &driverFS{base: fsys, recorded: map[string]string{}}
	src := cliche.FS("workflow", dfs)
	env := cliche.Env{
		Modules: map[string]any{
			"lgtm":       cliche.JSFS(sdkFS(), "index.js"),
			"_lgtm_host": makeHostModule(),
		},
		Node: 0,
	}
	var argJSON string
	if arg != nil {
		b, err := json.Marshal(arg)
		if err != nil {
			return "", nil, err
		}
		argJSON = string(b)
	}
	res, err := cliche.Call(ctx, src, driverFile, "", env, entry, op, argJSON)
	if err != nil {
		return "", dfs.recorded, rewriteDriverError(err, entryDisplay)
	}
	str, ok := res.(string)
	if !ok {
		return "", dfs.recorded, fmt.Errorf("%s: unexpected driver return type %T", entryDisplay, res)
	}
	return str, dfs.recorded, nil
}

// Build loads and validates the workflow module at entry inside fsys and returns its frozen Snapshot.
func Build(ctx context.Context, fsys fs.FS, entry string) (*Snapshot, error) {
	cleanEntry := path.Clean(entry)
	raw, recorded, err := callDriver(ctx, fsys, cleanEntry, cleanEntry, "build", nil, hostHooks{entryDisplay: cleanEntry})
	if err != nil {
		return nil, err
	}
	var out struct {
		Description string `json:"description"`
		Graph       Graph  `json:"graph"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if err := out.Graph.ValidateGraph(); err != nil {
		var loc *locatedError
		if errors.As(err, &loc) {
			return nil, err
		}
		return nil, fmt.Errorf("%s: %w", cleanEntry, err)
	}
	return &Snapshot{
		Name:        strings.TrimSuffix(path.Base(cleanEntry), ".js"),
		EntryFile:   cleanEntry,
		EntryKey:    cleanEntry,
		Description: out.Description,
		SDKVersion:  SDKVersion,
		Digest:      computeDigest(recorded),
		Modules:     recorded,
		Graph:       out.Graph,
	}, nil
}

// BuildDir opens dir with os.OpenRoot so module reads stay confined to dir, then builds entry.
func BuildDir(ctx context.Context, dir, entry string) (*Snapshot, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return Build(ctx, root.FS(), entry)
}

func computeDigest(modules map[string]string) string {
	h := sha256.New()
	for _, k := range slices.Sorted(maps.Keys(modules)) {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(modules[k]))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

type workflowDir struct {
	dir    string
	source string
}

// workflowDirs lists where workflows are found, the one that wins a name clash first: <repo>/.lgtm/workflows, then
// <personalDir>/workflows.
func workflowDirs(personalDir, repoDir string) []workflowDir {
	return []workflowDir{
		{dir: rundir.Workflows(rundir.Root(repoDir)), source: "repo"},
		{dir: filepath.Join(personalDir, "workflows"), source: "personal"},
	}
}

// Find locates and inspects a single workflow by name in the directories of workflowDirs, without loading unrelated
// files in them.
func Find(personalDir, repoDir, name string) (Discovered, error) {
	if err := rundir.Segment(name); err != nil {
		return Discovered{}, fmt.Errorf("invalid workflow name %q: %w", name, err)
	}
	file := name + ".js"
	ctx := context.Background()
	for _, ds := range workflowDirs(personalDir, repoDir) {
		root, err := os.OpenRoot(ds.dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Discovered{}, err
		}
		info, err := root.Stat(file)
		if errors.Is(err, os.ErrNotExist) || (err == nil && info.IsDir()) {
			root.Close()
			continue
		}
		if err != nil {
			root.Close()
			return Discovered{}, err
		}
		fullPath := filepath.Join(ds.dir, file)
		raw, _, err := callDriver(ctx, root.FS(), file, fullPath, "inspect", nil, hostHooks{entryDisplay: fullPath})
		root.Close()
		if err != nil {
			return Discovered{}, err
		}
		var meta struct {
			Library     bool   `json:"library"`
			Description string `json:"description"`
		}
		if err := json.Unmarshal([]byte(raw), &meta); err != nil {
			return Discovered{}, fmt.Errorf("%s: %w", fullPath, err)
		}
		if meta.Library {
			continue
		}
		return Discovered{
			Name:        name,
			Source:      ds.source,
			File:        fullPath,
			Dir:         ds.dir,
			Description: meta.Description,
		}, nil
	}
	return Discovered{}, fmt.Errorf("workflow %q not found", name)
}

// Discover scans the *.js files of the directories of workflowDirs, skipping shared library modules that export
// neither description nor workflow. Repository workflows win on a name clash.
func Discover(personalDir, repoDir string) ([]Discovered, error) {
	seen := map[string]bool{}
	var out []Discovered
	ctx := context.Background()

	for _, ds := range workflowDirs(personalDir, repoDir) {
		root, err := os.OpenRoot(ds.dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		err = func() error {
			defer root.Close()
			entries, err := fs.ReadDir(root.FS(), ".")
			if err != nil {
				return err
			}
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") {
					continue
				}
				names = append(names, e.Name())
			}
			slices.Sort(names)
			for _, file := range names {
				wfName := strings.TrimSuffix(file, ".js")
				if err := rundir.Segment(wfName); err != nil {
					return fmt.Errorf("%s: invalid workflow name %q: %w", filepath.Join(ds.dir, file), wfName, err)
				}
				if seen[wfName] {
					continue
				}
				fullPath := filepath.Join(ds.dir, file)
				raw, _, err := callDriver(ctx, root.FS(), file, fullPath, "inspect", nil, hostHooks{entryDisplay: fullPath})
				if err != nil {
					return err
				}
				var info struct {
					Library     bool   `json:"library"`
					Description string `json:"description"`
				}
				if err := json.Unmarshal([]byte(raw), &info); err != nil {
					return fmt.Errorf("%s: %w", fullPath, err)
				}
				if info.Library {
					continue
				}
				seen[wfName] = true
				out = append(out, Discovered{
					Name:        wfName,
					Source:      ds.source,
					File:        fullPath,
					Dir:         ds.dir,
					Description: info.Description,
				})
			}
			return nil
		}()
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b Discovered) int {
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func (s *Snapshot) moduleFS() (fs.FS, string) {
	m := make(fstest.MapFS, len(s.Modules))
	for k, v := range s.Modules {
		m[path.Clean(strings.ReplaceAll(k, `\`, "/"))] = &fstest.MapFile{Data: []byte(v)}
	}
	raw := s.EntryKey
	if raw == "" {
		raw = s.EntryFile
	}
	entry := path.Clean(strings.ReplaceAll(raw, `\`, "/"))
	if _, ok := m[entry]; !ok {
		if base := path.Base(entry); m[base] != nil {
			entry = base
		}
	}
	return m, entry
}

type jsTaskContext struct {
	ID         string              `json:"id"`
	Workflow   string              `json:"workflow"`
	Reason     string              `json:"reason"`
	Step       string              `json:"step"`
	Round      int                 `json:"round"`
	Repo       string              `json:"repo"`
	RunDir     string              `json:"runDir"`
	Worktree   string              `json:"worktree"`
	TaskFile   string              `json:"taskFile"`
	History    []HistoryEntry      `json:"history"`
	Answers    map[string][]string `json:"answers"`
	AllAnswers []string            `json:"allAnswers,omitempty"`
}

func toJSTask(tc TaskContext) jsTaskContext {
	ans := tc.Answers
	if ans == nil {
		ans = map[string][]string{}
	}
	hist := tc.History
	if hist == nil {
		hist = []HistoryEntry{}
	}
	return jsTaskContext{
		ID:         tc.ID,
		Workflow:   tc.Workflow,
		Reason:     tc.Reason,
		Step:       tc.Step,
		Round:      tc.Round,
		Repo:       tc.Repo,
		RunDir:     tc.RunDir,
		Worktree:   tc.Worktree,
		TaskFile:   tc.TaskFile,
		History:    hist,
		Answers:    ans,
		AllAnswers: tc.AllAnswers,
	}
}

// Worktree evaluates the workflow's setWorktree template or callback against tc and resolves it relative to repoDir.
// Returns "" if the workflow declared no worktree.
func (s *Snapshot) Worktree(ctx context.Context, repoDir string, tc TaskContext) (string, error) {
	if !s.Graph.HasWorktree {
		return "", nil
	}
	fsys, entry := s.moduleFS()
	raw, _, err := callDriver(ctx, fsys, entry, s.EntryFile, "worktree", map[string]any{
		"task": toJSTask(tc),
	}, hostHooks{entryDisplay: s.EntryFile})
	if err != nil {
		return "", err
	}
	var out struct {
		Worktree string `json:"worktree"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return "", err
	}
	if out.Worktree == "" {
		return "", nil
	}
	p := settings.ExpandHome(out.Worktree)
	if !filepath.IsAbs(p) {
		p = filepath.Join(repoDir, p)
	}
	return filepath.Clean(p), nil
}

// Enter computes the evaluated Briefs for entering step with tc.
func (s *Snapshot) Enter(ctx context.Context, step string, tc TaskContext) ([]Brief, error) {
	fsys, entry := s.moduleFS()
	raw, _, err := callDriver(ctx, fsys, entry, s.EntryFile, "enter", map[string]any{
		"step": step,
		"task": toJSTask(tc),
	}, hostHooks{entryDisplay: s.EntryFile})
	if err != nil {
		return nil, err
	}
	var out struct {
		Briefs []Brief `json:"briefs"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out.Briefs, nil
}

// ProbeEnter runs role init and step callbacks against a safe probe TaskContext for preflight checks.
// When a dynamic step callback throws on the probe context, it returns whatever static brief items were collected
// along with dynamicSkipped = true.
func (s *Snapshot) ProbeEnter(ctx context.Context, step string, tc TaskContext) ([]Brief, bool, error) {
	fsys, entry := s.moduleFS()
	raw, _, err := callDriver(ctx, fsys, entry, s.EntryFile, "probeEnter", map[string]any{
		"step": step,
		"task": toJSTask(tc),
	}, hostHooks{entryDisplay: s.EntryFile})
	if err != nil {
		return nil, false, err
	}
	var out struct {
		Briefs         []Brief `json:"briefs"`
		DynamicSkipped bool    `json:"dynamicSkipped"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, false, err
	}
	return out.Briefs, out.DynamicSkipped, nil
}

// Evaluate picks the first matching transition out of step (propagating through nested workflow exits) given outcomes,
// runtime tc, and taken transition counts.
func (s *Snapshot) Evaluate(ctx context.Context, step string, tc TaskContext, outcomes []LaunchOutcome, taken map[TransitionKey]int) (*EvalResult, error) {
	fsys, entry := s.moduleFS()
	takenWire := make(map[string]int, len(taken))
	for k, v := range taken {
		takenWire[fmt.Sprintf("%s\x00%d", k.From, k.Idx)] = v
	}
	if outcomes == nil {
		outcomes = []LaunchOutcome{}
	}
	raw, _, err := callDriver(ctx, fsys, entry, s.EntryFile, "evaluate", map[string]any{
		"step":     step,
		"task":     toJSTask(tc),
		"outcomes": outcomes,
		"taken":    takenWire,
	}, hostHooks{entryDisplay: s.EntryFile})
	if err != nil {
		return nil, err
	}
	var res EvalResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// RunCommands runs the distinct commands of cmds once each, in the order they first appear, in cwd and without a
// shell. Every program is checked before any runs: one outside allowed or not found refuses the whole list.
// A non-zero exit code is part of a command's log, not an error.
func RunCommands(ctx context.Context, cmds []Command, cwd string, allowed []string) ([]CommandLog, error) {
	distinct := DistinctCommands(cmds)
	for _, c := range distinct {
		if err := CheckProgram(c.Program, cwd, allowed); err != nil {
			return nil, err
		}
	}
	logs := make([]CommandLog, 0, len(distinct))
	for _, c := range distinct {
		log, err := execProgram(ctx, c.Program, programPath(c.Program, cwd), c.Args, cwd)
		if err != nil {
			return nil, fmt.Errorf("program %q: %w", c.Program, err)
		}
		logs = append(logs, log)
	}
	return logs, nil
}

// DistinctCommands returns cmds without repeats of the same program and arguments, in first-appearance order.
func DistinctCommands(cmds []Command) []Command {
	var out []Command
	for _, c := range cmds {
		if !slices.ContainsFunc(out, func(o Command) bool { return o.Program == c.Program && slices.Equal(o.Args, c.Args) }) {
			out = append(out, c)
		}
	}
	return out
}

// CheckProgram refuses a program that allowed-programs does not list or that is not found. A bare name is looked up on
// PATH; a path, such as ./scripts/check.sh, is looked up where it points, a relative one in cwd, the directory the command
// runs in. The refusal names what was searched: the absolute path or the PATH directories.
func CheckProgram(program, cwd string, allowed []string) error {
	if !slices.Contains(allowed, program) {
		return fmt.Errorf("program %q is not allowed; add it to allowed-programs in personal or local settings", program)
	}
	path := programPath(program, cwd)
	if _, err := exec.LookPath(path); err != nil {
		if hasSeparator(program) {
			if abs, absErr := filepath.Abs(path); absErr == nil {
				path = abs
			}
			return fmt.Errorf("program %q is not found: looked for %s", program, path)
		}
		return fmt.Errorf("program %q is not found on PATH: looked in %s", program, os.Getenv("PATH"))
	}
	return nil
}

// hasSeparator reports whether program is a path: it is looked up where it points, never on PATH.
func hasSeparator(program string) bool {
	return strings.ContainsRune(program, '/') || strings.ContainsRune(program, filepath.Separator)
}

// programPath is the path a program is checked and started by: a relative path with a separator becomes the absolute
// native path under cwd, because Windows starts a .bat through cmd.exe, which reads the "/" of "./x.bat" as a switch.
func programPath(program, cwd string) string {
	if cwd != "" && !filepath.IsAbs(program) && hasSeparator(program) {
		return filepath.Join(cwd, program)
	}
	return program
}

// execProgram starts path and logs the command under program, the name the workflow gave it.
func execProgram(ctx context.Context, program, path string, args []string, cwd string) (CommandLog, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	env := os.Environ()
	if program == "git" {
		env = repo.CleanGitEnv(env)
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	entry := CommandLog{
		Program: program,
		Args:    slices.Clone(args),
		Cwd:     cwd,
		Stdout:  strings.TrimRight(stdout.String(), "\r\n"),
		Stderr:  strings.TrimRight(stderr.String(), "\r\n"),
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			entry.ExitCode = exitErr.ExitCode()
			return entry, nil
		}
		entry.ExitCode = -1
		return entry, err
	}
	return entry, nil
}
