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
	lastBrief    func(role string, inGroup bool) string
	sh           func(ctx context.Context, req shRequest) (shResponse, error)
}

type shRequest struct {
	Program string   `json:"program"`
	Args    []string `json:"args"`
	Cwd     string   `json:"cwd"`
}

type shResponse struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exitCode"`
}

func makeHostModule(h hostHooks) *cliche.Object {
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
	lastBrief := cliche.Func(func(_ context.Context, args ...any) (any, error) {
		if h.lastBrief == nil || len(args) < 2 {
			return "", nil
		}
		role, _ := args[0].(string)
		inGroup, _ := args[1].(bool)
		return h.lastBrief(role, inGroup), nil
	})
	shFn := cliche.Async(func(ctx context.Context, args ...any) (any, error) {
		if h.sh == nil {
			return nil, errors.New("sh is only available inside a code step")
		}
		if len(args) < 1 {
			return nil, errors.New("sh: missing request")
		}
		raw, _ := args[0].(string)
		var req shRequest
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			return nil, err
		}
		resp, err := h.sh(ctx, req)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(resp)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	})
	return cliche.NewObject(
		[]string{"checkRoleOrSlot", "checkSegment", "checkStep", "place", "lastBrief", "sh"},
		[]any{checkRoleOrSlot, checkSegment, checkStep, place, lastBrief, shFn},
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
			"_lgtm_host": makeHostModule(hooks),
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

// Find locates and inspects a single workflow by name, checking <repo>/lgtm/workflows/<name>.js before
// <configDir>/lgtm/workflows/<name>.js without loading unrelated files in those directories.
func Find(configDir, repoDir, name string) (Discovered, error) {
	if err := rundir.Segment(name); err != nil {
		return Discovered{}, fmt.Errorf("invalid workflow name %q: %w", name, err)
	}
	type dirSpec struct {
		dir    string
		source string
	}
	dirs := []dirSpec{
		{dir: filepath.Join(repoDir, "lgtm", "workflows"), source: "repo"},
		{dir: filepath.Join(configDir, "lgtm", "workflows"), source: "personal"},
	}
	file := name + ".js"
	ctx := context.Background()
	for _, ds := range dirs {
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

// Discover scans <repo>/lgtm/workflows/*.js then <configDir>/lgtm/workflows/*.js, skipping shared library modules
// that export neither description nor workflow. Repository workflows win on a name clash.
func Discover(configDir, repoDir string) ([]Discovered, error) {
	type dirSpec struct {
		dir    string
		source string
	}
	dirs := []dirSpec{
		{dir: filepath.Join(repoDir, "lgtm", "workflows"), source: "repo"},
		{dir: filepath.Join(configDir, "lgtm", "workflows"), source: "personal"},
	}
	seen := map[string]bool{}
	var out []Discovered
	ctx := context.Background()

	for _, ds := range dirs {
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
	Data       map[string]string   `json:"data"`
	Answers    map[string][]string `json:"answers"`
	AllAnswers []string            `json:"allAnswers,omitempty"`
}

func toJSTask(tc TaskContext) jsTaskContext {
	data := tc.Data
	if data == nil {
		data = map[string]string{}
	}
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
		Data:       data,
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
	}, hostHooks{entryDisplay: s.EntryFile, lastBrief: tc.LastBrief})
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
	}, hostHooks{entryDisplay: s.EntryFile, lastBrief: tc.LastBrief})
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
	}, hostHooks{entryDisplay: s.EntryFile, lastBrief: tc.LastBrief})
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

// Evaluate picks the first matching transition out of step (propagating through nested machine exits) given outcomes,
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
	}, hostHooks{entryDisplay: s.EntryFile, lastBrief: tc.LastBrief})
	if err != nil {
		return nil, err
	}
	var res EvalResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// RunCode executes a State.code step with sh restricted to allowedPrograms. Even on error, the returned *CodeResult
// retains all commands already executed.
func (s *Snapshot) RunCode(ctx context.Context, step string, tc TaskContext, allowedPrograms []string) (*CodeResult, error) {
	return s.runCode(ctx, step, tc, allowedPrograms, false)
}

func (s *Snapshot) runCode(ctx context.Context, step string, tc TaskContext, allowedPrograms []string, dryRun bool) (*CodeResult, error) {
	fsys, entry := s.moduleFS()
	var mu sync.Mutex
	var logs []CommandLog
	var deniedErr error

	defaultCwd := tc.Repo
	if tc.Worktree != "" {
		if info, err := os.Stat(tc.Worktree); err == nil && info.IsDir() {
			defaultCwd = tc.Worktree
		} else if dryRun {
			defaultCwd = tc.Worktree
		}
	}

	shHandler := func(runCtx context.Context, req shRequest) (shResponse, error) {
		cwd := req.Cwd
		if cwd == "" {
			cwd = defaultCwd
		}
		if dryRun {
			mu.Lock()
			logs = append(logs, CommandLog{Program: req.Program, Args: req.Args, Cwd: cwd, ExitCode: 0})
			mu.Unlock()
			return shResponse{Stdout: "", Stderr: "", ExitCode: 0}, nil
		}
		if !slices.Contains(allowedPrograms, req.Program) {
			err := fmt.Errorf("program %q is not allowed; add it to allowed-programs in personal or local settings", req.Program)
			mu.Lock()
			if deniedErr == nil {
				deniedErr = err
			}
			mu.Unlock()
			return shResponse{}, err
		}
		logEntry, execErr := execProgram(runCtx, req.Program, req.Args, cwd)
		mu.Lock()
		logs = append(logs, logEntry)
		mu.Unlock()
		if execErr != nil {
			return shResponse{}, execErr
		}
		return shResponse{Stdout: logEntry.Stdout, Stderr: logEntry.Stderr, ExitCode: logEntry.ExitCode}, nil
	}

	raw, _, err := callDriver(ctx, fsys, entry, s.EntryFile, "runCode", map[string]any{
		"step": step,
		"task": toJSTask(tc),
	}, hostHooks{entryDisplay: s.EntryFile, lastBrief: tc.LastBrief, sh: shHandler})

	mu.Lock()
	captured := slices.Clone(logs)
	denied := deniedErr
	mu.Unlock()

	if denied != nil {
		return &CodeResult{Commands: captured}, denied
	}
	if err != nil {
		return &CodeResult{Commands: captured}, err
	}
	var out struct {
		Outcome string            `json:"outcome"`
		Reroute string            `json:"reroute"`
		Data    map[string]string `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return &CodeResult{Commands: captured}, err
	}
	return &CodeResult{
		Outcome:  out.Outcome,
		Reroute:  out.Reroute,
		Data:     out.Data,
		Commands: captured,
	}, nil
}

// RunCheck executes one workflow CheckSpec through the same allowed-programs gate and argv execution as sh.
func RunCheck(ctx context.Context, check CheckSpec, cwd string, allowedPrograms []string) (CommandLog, error) {
	if !slices.Contains(allowedPrograms, check.Program) {
		return CommandLog{}, fmt.Errorf("program %q is not allowed; add it to allowed-programs in personal or local settings", check.Program)
	}
	logEntry, execErr := execProgram(ctx, check.Program, check.Args, cwd)
	if execErr != nil {
		return logEntry, execErr
	}
	if logEntry.ExitCode != 0 {
		msg := logEntry.Stderr
		if msg == "" {
			msg = logEntry.Stdout
		}
		return logEntry, fmt.Errorf("check %s (%s) exited with code %d: %s", check.Name, check.Program, logEntry.ExitCode, msg)
	}
	return logEntry, nil
}

func execProgram(ctx context.Context, program string, args []string, cwd string) (CommandLog, error) {
	cmd := exec.CommandContext(ctx, program, args...)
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
