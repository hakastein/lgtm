package drawing_test

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/drawing"
	"github.com/hakastein/lgtm/internal/workflow"
)

func nested(t *testing.T) *workflow.Snapshot {
	t.Helper()
	snap, err := workflow.BuildDir(context.Background(), "testdata", "task.js")
	require.NoError(t, err)
	return snap
}

func build(t *testing.T, body string) *workflow.Snapshot {
	t.Helper()
	dir := t.TempDir()
	src := `const { Workflow, Step, Gate, Role, limit } = require("lgtm");
const dev = new Role("dev");
const step = (...outcomes) => new Step(outcomes.reduce((s, o) => s.addOutcome(o, o + " happened"), dev.slot()));
exports.description = "test";
exports.workflow = () => {
` + body + "\n};\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "wf.js"), []byte(src), 0o644))
	snap, err := workflow.BuildDir(context.Background(), dir, "wf.js")
	require.NoError(t, err)
	return snap
}

func page(t *testing.T, snap *workflow.Snapshot, task *drawing.Task) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, drawing.Page(&b, &snap.Graph, snap.Description, task))
	return b.String()
}

func picture(t *testing.T, snap *workflow.Snapshot, task *drawing.Task, dark bool) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, drawing.SVG(&b, &snap.Graph, task, dark))
	return b.String()
}

var (
	levelRe = regexp.MustCompile(`(?s)<section data-level="([^"]*)".*?</section>`)
	stateRe = regexp.MustCompile(`<g class="(state[^"]*)" data-state="([^"]*)"`)
	lineRe  = regexp.MustCompile(`<g class="line" data-a="([^"]*)" data-b="([^"]*)"`)
	tagRe   = regexp.MustCompile(`(?s)<g class="tag".*?<text[^>]*>([^<]*)</text>`)
	countRe = regexp.MustCompile(`(?s)<g class="count".*?<text[^>]*>([^<]*)</text>`)
	boxRe   = regexp.MustCompile(`<title>[^<]*</title><(?:rect x="([\d.]+)" y="([\d.]+)" width="([\d.]+)" height="([\d.]+)"|path d="M([\d.]+) ([\d.]+)h([\d.]+)l14 ([\d.]+))`)
)

func levels(html string) map[string]string {
	out := map[string]string{}
	for _, m := range levelRe.FindAllStringSubmatch(html, -1) {
		out[m[1]] = m[0]
	}
	return out
}

func column(re *regexp.Regexp, s string, i int) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		out = append(out, m[i])
	}
	return out
}

func current(level string) []string {
	var out []string
	for _, m := range stateRe.FindAllStringSubmatch(level, -1) {
		if strings.Contains(m[1], "current") {
			out = append(out, m[2])
		}
	}
	return out
}

func TestEveryStepIsAStateOfItsOwnLevel(t *testing.T) {
	snap := nested(t)
	drawn := levels(page(t, snap, nil))
	for name, st := range snap.Graph.Steps {
		if st.Kind == workflow.KindExit {
			continue
		}
		assert.Equal(t, 1, len(slices.DeleteFunc(column(stateRe, drawn[st.Parent], 2), func(s string) bool { return s != name })), "%s in level %q", name, st.Parent)
	}
}

func TestStatesOfALevelDoNotOverlap(t *testing.T) {
	for box, level := range levels(page(t, nested(t), nil)) {
		var rects [][4]float64
		for _, m := range boxRe.FindAllStringSubmatch(level, -1) {
			at := 1
			if m[1] == "" {
				at = 5
			}
			var r [4]float64
			for i := range r {
				v, err := strconv.ParseFloat(m[at+i], 64)
				require.NoError(t, err)
				r[i] = v
			}
			if at == 5 {
				r[3] *= 2
			}
			rects = append(rects, r)
		}
		require.Len(t, rects, len(stateRe.FindAllString(level, -1)))
		for i, a := range rects {
			for _, b := range rects[:i] {
				assert.False(t, a[0] < b[0]+b[2] && b[0] < a[0]+a[2] && a[1] < b[1]+b[3] && b[1] < a[1]+a[3], "level %q: %v and %v", box, a, b)
			}
		}
	}
}

func TestATaskHighlightsItsStepOnEveryLevelAndCountsItsLimits(t *testing.T) {
	snap := nested(t)
	taken := map[workflow.TransitionKey]int{}
	for i, tr := range snap.Graph.Transitions["review-triage"] {
		if tr.Outcome == "FIX" && tr.LimitMax > 0 {
			taken[workflow.TransitionKey{From: "review-triage", Idx: i}] = 2
		}
	}
	html := page(t, snap, &drawing.Task{Step: "review-triage", Taken: taken})
	drawn := levels(html)
	assert.Equal(t, []string{"build"}, current(drawn[""]))
	assert.Equal(t, []string{"review-triage"}, current(drawn["build"]))
	assert.ElementsMatch(t, []string{"2/3", "0/3"}, column(countRe, drawn["build"], 1))
	assert.Empty(t, current(page(t, snap, nil)))
	assert.NotContains(t, picture(t, snap, &drawing.Task{Step: "review-triage", Taken: taken}, true), "@keyframes")
}

func TestALimitOnTheTransitionOfANestedWorkflowBelongsToTheStepThatLeavesIt(t *testing.T) {
	drawn := levels(page(t, build(t, `
  const inner = new Workflow("inner");
  inner.addStep("check", step("PASS", "FAIL"));
  inner.addExit("ok");
  inner.addExit("bad");
  inner.setStartStep("check");
  inner.addTransition("check", "ok", "PASS");
  inner.addTransition("check", "bad", "FAIL");
  const wf = new Workflow("wf");
  wf.addStep("code", step("DONE"));
  wf.addStep("inner", inner);
  wf.addStep("decide", new Gate("?").addOutcome("GO", "go"));
  wf.addExit("done");
  wf.setStartStep("code");
  wf.addTransition("code", "inner", "DONE");
  wf.addTransition("inner", "done", "ok");
  wf.addTransition("inner", "code", "bad", limit(4));
  wf.addTransition("inner", "decide", "bad");
  wf.addTransition("decide", "done", "GO");
  return wf;`), nil))
	assert.ElementsMatch(t, []string{"↩ code ≤ 4", "→ decide"}, column(tagRe, drawn["inner"], 1))
	assert.Contains(t, column(countRe, drawn[""], 1), "≤ 4")
}

func TestAWayOutOfANestedWorkflowLeadsToTheStepItGoesOnTo(t *testing.T) {
	snap := nested(t)
	html := page(t, snap, nil)
	drawn := levels(html)
	gate := regexp.MustCompile(`(?s)data-state="qa-gate".*?</g></g>`).FindString(drawn["verify"])
	require.NotEmpty(t, gate)
	leads := column(regexp.MustCompile(`class="tag"[^>]*data-leads="([^"]*)"`), gate, 1)
	assert.ElementsMatch(t, []string{"ci", "tests", "design", "cleanup-abandoned"}, leads)
	for _, leaf := range leads {
		assert.Contains(t, column(stateRe, drawn[snap.Graph.Steps[leaf].Parent], 2), leaf)
	}
}

func TestAnEarlyEndIsAStateOfTheTopLevelAndATagInsideANestedWorkflow(t *testing.T) {
	drawn := levels(page(t, nested(t), nil))
	var from []string
	for _, m := range lineRe.FindAllStringSubmatch(drawn[""], -1) {
		if m[2] == "rerouted" {
			from = append(from, m[1])
		}
	}
	assert.ElementsMatch(t, []string{"plan", "build"}, from)
	assert.Contains(t, column(tagRe, drawn["build"], 1), "■ rerouted")
	assert.NotContains(t, column(lineRe, drawn["build"], 2), "rerouted")
}

func TestTagsStayInsideThePicture(t *testing.T) {
	tag := regexp.MustCompile(`(?s)<g class="tag".*?<rect class="shape" x="([-\d.]+)" y="([-\d.]+)" width="([\d.]+)"`)
	box := regexp.MustCompile(`viewBox="0 0 ([\d.]+) ([\d.]+)"`)
	number := func(s string) float64 {
		v, err := strconv.ParseFloat(s, 64)
		require.NoError(t, err)
		return v
	}
	for name, level := range levels(page(t, nested(t), nil)) {
		size := box.FindStringSubmatch(level)
		require.NotNil(t, size, name)
		for _, m := range tag.FindAllStringSubmatch(level, -1) {
			assert.GreaterOrEqual(t, number(m[1]), 0.0, name)
			assert.GreaterOrEqual(t, number(m[2]), 0.0, name)
			assert.LessOrEqual(t, number(m[1])+number(m[3]), number(size[1]), name)
			assert.LessOrEqual(t, number(m[2])+18, number(size[2]), name)
		}
	}
}

func TestALevelOpensInsideALevel(t *testing.T) {
	snap := build(t, `
  const deep = new Workflow("deep");
  deep.addStep("core", step("DONE"));
  deep.addExit("out");
  deep.setStartStep("core");
  deep.addTransition("core", "out", "DONE");
  const middle = new Workflow("middle");
  middle.addStep("deep", deep);
  middle.addExit("out");
  middle.setStartStep("deep");
  middle.addTransition("deep", "out", "out");
  const wf = new Workflow("wf");
  wf.addStep("middle", middle);
  wf.addExit("done");
  wf.setStartStep("middle");
  wf.addTransition("middle", "done", "out");
  return wf;`)
	drawn := levels(page(t, snap, &drawing.Task{Step: "core"}))
	assert.Equal(t, []string{"middle"}, current(drawn[""]))
	assert.Equal(t, []string{"deep"}, current(drawn["middle"]))
	assert.Equal(t, []string{"core"}, current(drawn["deep"]))
	for _, text := range []string{"core", "deep", "middle"} {
		assert.Contains(t, picture(t, snap, nil, true), `data-state="`+text+`"`)
	}
}

func TestALoopWithoutLimitAndGateIsMarked(t *testing.T) {
	loop := func(guard string) string {
		return `
  const wf = new Workflow("wf");
  wf.addStep("code", step("DONE"));
  wf.addStep("review", step("FIX", "PASS"));
  wf.addExit("done");
  wf.setStartStep("code");
  wf.addTransition("code", "review", "DONE");
  wf.addTransition("review", "code", "FIX"` + guard + `);
  wf.addTransition("review", "done", "FIX");
  wf.addTransition("review", "done", "PASS");
  return wf;`
	}
	endless := page(t, build(t, strings.Replace(loop(""), `wf.addTransition("review", "done", "FIX");`, "", 1)), nil)
	assert.Contains(t, column(countRe, endless, 1), "no limit")
	assert.Contains(t, endless, "may never end")

	limited := page(t, build(t, loop(", limit(2)")), nil)
	assert.Equal(t, []string{"≤ 2"}, column(countRe, limited, 1))
	assert.NotContains(t, limited, "may never end")
	assert.Equal(t, []string{"review"}, column(regexp.MustCompile(`data-a="([^"]*)" data-b="done"`), limited, 1), "the main path passes a return declared first")
}

func TestAWorkflowThatOnlyLoopsIsDrawn(t *testing.T) {
	snap := build(t, `
  const wf = new Workflow("wf");
  wf.addStep("watch", step("AGAIN", "STOP"));
  wf.addExit("done");
  wf.setStartStep("watch");
  wf.addTransition("watch", "watch", "AGAIN");
  wf.addTransition("watch", "done", "STOP");
  return wf;`)
	html := page(t, snap, nil)
	assert.Equal(t, []string{"↻ watch no limit"}, column(tagRe, html, 1))
	assert.Equal(t, []string{"watch"}, column(lineRe, html, 1))
}

func TestAnEndlessLoopInsideANestedWorkflowIsMarkedOnItsLevel(t *testing.T) {
	drawn := levels(page(t, build(t, `
  const sub = new Workflow("sub");
  sub.addStep("work", step("LOOP", "DONE"));
  sub.addExit("out");
  sub.setStartStep("work");
  sub.addTransition("work", "work", "LOOP");
  sub.addTransition("work", "out", "DONE");
  const wf = new Workflow("wf");
  wf.addStep("sub", sub);
  wf.addExit("done");
  wf.setStartStep("sub");
  wf.addTransition("sub", "done", "out");
  return wf;`), nil))
	assert.Equal(t, []string{"↻ work no limit"}, column(tagRe, drawn["sub"], 1))
	assert.Empty(t, column(countRe, drawn[""], 1))
}

func TestAnEndedTaskIsHighlightedOnThePicture(t *testing.T) {
	snap := nested(t)
	still := func(step string) string { return picture(t, snap, &drawing.Task{Step: step}, true) }
	assert.NotEqual(t, still(""), still("rerouted"), "an exit drawn as a state")
	assert.NotEqual(t, still(""), still("abandoned"), "an exit drawn as a tag")
	assert.NotEqual(t, still("rejected"), still("abandoned"))
}

func TestThePictureIsWellFormedXML(t *testing.T) {
	d := xml.NewDecoder(strings.NewReader(picture(t, build(t, `
  const wf = new Workflow("a<b&c");
  wf.addStep("x<y&z", step("PASS", "FAIL"));
  wf.addStep("next", step("DONE"));
  wf.addExit("done");
  wf.setStartStep("x<y&z");
  wf.addTransition("x<y&z", "next", (r) => r.count("PASS") < 2);
  wf.addTransition("x<y&z", "done", (r) => r.count("PASS") >= 2);
  wf.addTransition("next", "done", "DONE");
  return wf;`), nil, false)))
	for {
		_, err := d.Token()
		if errors.Is(err, io.EOF) {
			return
		}
		require.NoError(t, err)
	}
}

func TestThePicturesOfTheReadmeShowTheReferenceWorkflow(t *testing.T) {
	snap, err := workflow.BuildDir(context.Background(), filepath.Join("..", "..", "skills", "setup-lgtm", "workflows"), "task.js")
	require.NoError(t, err)
	for name, dark := range map[string]bool{"workflow-dark.svg": true, "workflow-light.svg": false} {
		kept, err := os.ReadFile(filepath.Join("..", "..", "docs", name))
		require.NoError(t, err)
		assert.True(t, string(kept) == picture(t, snap, nil, dark), "docs/%s is out of date: run make drawing", name)
	}
}
