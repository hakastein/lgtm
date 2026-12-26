package pipeline_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func TestLaunchFilesFollowTheLiveModelsAndNeverTakeTheNameOfAnother(t *testing.T) {
	type step struct {
		models   string
		report   string
		relaunch string
	}
	type launch struct {
		model    string
		reported bool
		brief    string
		answer   string
		helpers  []string
	}
	for _, tc := range []struct {
		name  string
		steps []step
		want  []launch
	}{
		{
			"one model leaves its name out",
			[]step{{models: "dev: opus; writer: neon"}},
			[]launch{{"opus", false, "1-dev", "1-dev", []string{"dev/1-writer"}}},
		},
		{
			"several models each have files of their own",
			[]step{{models: "dev: opus high, opus low; writer: neon, sonnet"}},
			[]launch{
				{"opus high", false, "1-dev-opus high", "1-dev-opus high", []string{"dev-opus high/1-writer-neon", "dev-opus high/1-writer-sonnet"}},
				{"opus low", false, "1-dev-opus low", "1-dev-opus low", []string{"dev-opus low/1-writer-neon", "dev-opus low/1-writer-sonnet"}},
			},
		},
		{
			"a model added after a report waits for its own",
			[]step{{models: "dev: A; writer: W", report: "A"}, {models: "dev: A, B; writer: W"}},
			[]launch{
				{"A", true, "1-dev", "1-dev", []string{"dev/1-writer"}},
				{"B", false, "1-dev-B", "1-dev-B", []string{"dev-B/1-writer"}},
			},
		},
		{
			"a launch opened under one name reports under it after a model is added",
			[]step{{models: "dev: A; writer: W", report: "A", relaunch: "A"}, {models: "dev: A, B; writer: W", report: "A"}},
			[]launch{
				{"A", true, "1.2-dev", "1.2-dev", []string{"dev/1.2-writer"}},
				{"B", false, "1-dev-B", "1-dev-B", []string{"dev-B/1-writer"}},
			},
		},
		{
			"the model that replaced the only one is the one that reported",
			[]step{{models: "dev: A; writer: W", relaunch: "A"}, {models: "dev: B; writer: W", report: "B"}, {models: "dev: A, B; writer: W"}},
			[]launch{
				{"A", false, "1-dev-A", "1-dev-A", []string{"dev-A/1-writer"}},
				{"B", true, "1.2-dev", "1.2-dev", []string{"dev/1.2-writer"}},
			},
		},
		{
			"a superseded attempt never comes back with its model",
			[]step{{models: "dev: A; writer: W", report: "A", relaunch: "A"}, {models: "dev: B; writer: W", report: "B"}, {models: "dev: A; writer: W"}},
			[]launch{{"A", true, "1.2-dev", "1.2-dev", []string{"dev/1.2-writer"}}},
		},
		{
			"an open relaunch waits for the model that replaced several",
			[]step{{models: "dev: A, B; writer: W", report: "A", relaunch: "A"}, {report: "B"}, {models: "dev: C; writer: W"}},
			[]launch{{"C", false, "1.2-dev-A", "1.2-dev-A", []string{"dev-A/1.2-writer"}}},
		},
		{
			"a model that differs in case takes the next attempt",
			[]step{{models: "dev: Opus, B; writer: W", report: "Opus"}, {models: "dev: opus, B; writer: W", report: "opus"}},
			[]launch{
				{"opus", true, "1.2-dev-opus", "1.2-dev-opus", []string{"dev-opus/1.2-writer"}},
				{"B", false, "1-dev-B", "1-dev-B", []string{"dev-B/1-writer"}},
			},
		},
		{
			"helpers stay in the folder of the brief when one model is left",
			[]step{{models: "dev: A, B; writer: W", relaunch: "A"}, {models: "dev: A; writer: W"}},
			[]launch{{"A", false, "1.2-dev-A", "1.2-dev-A", []string{"dev-A/1.2-writer"}}},
		},
		{
			"every relaunch opens the next attempt, reported or not",
			[]step{{models: "dev: A; writer: W", report: "A", relaunch: "A"}, {relaunch: "A"}, {report: "A", relaunch: "A"}},
			[]launch{{"A", false, "1.4-dev", "1.4-dev", []string{"dev/1.4-writer"}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := featureEnv(t)
			task := start(t, e)
			for _, s := range tc.steps {
				if s.models != "" {
					e.Settings.Models = models(s.models)
				}
				if s.report != "" {
					report(t, e, task, "dev", s.report, "DONE")
				}
				if s.relaunch != "" {
					_, err := e.Relaunch(task, "dev", s.relaunch)
					require.NoError(t, err)
				}
			}
			var got []launch
			for _, l := range launches(t, e, task) {
				item := launch{model: l.Model.String(), reported: l.Reported()}
				item.brief = filepath.Base(l.BriefPath[:len(l.BriefPath)-len(".md")])
				item.answer = filepath.Base(l.AnswerPath[:len(l.AnswerPath)-len(".md")])
				assert.Equal(t, "briefs/build/"+item.brief+".md", underTasks(t, e, l.BriefPath))
				assert.Equal(t, "build/"+item.answer+".md", underTasks(t, e, l.AnswerPath))
				for _, h := range l.Helpers {
					rel, err := filepath.Rel(filepath.Join(filepath.Dir(l.BriefPath), "helpers"), h.BriefPath)
					require.NoError(t, err)
					item.helpers = append(item.helpers, filepath.ToSlash(rel[:len(rel)-len(".md")]))
				}
				got = append(got, item)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestALaunchContinuesTheAgentOfItsModelFromAnEarlierRound(t *testing.T) {
	e := featureEnv(t)
	e.Settings.Models = models("default: opus; dev: opus, neon")
	task := start(t, e)
	first := launches(t, e, task)
	assert.Equal(t, pipeline.ResumeNew, first[0].Resume)

	report(t, e, task, "dev", "opus", "DONE")
	report(t, e, task, "dev", "neon", "DONE")
	advance(t, e, task, "")
	assert.Empty(t, launches(t, e, task)[0].Resume, "the reviewer's brief resumes no role")
	report(t, e, task, "reviewer", "", "FOUND")
	advance(t, e, task, "")

	second := launches(t, e, task)
	assert.Equal(t, first[0].BriefPath, second[0].Resume)
	assert.Equal(t, first[1].BriefPath, second[1].Resume)
}

func TestABriefResumesTheRoleItNamesAsFarAsItAsks(t *testing.T) {
	e := featureEnv(t)
	e.Snap = workflowOf(t, "resume.js")
	task := start(t, e)
	first := launches(t, e, task)[0].BriefPath
	report(t, e, task, "dev", "", "DONE")
	advance(t, e, task, "")
	require.Equal(t, "fix", task.Step)
	assert.Equal(t, first, launches(t, e, task)[0].Resume, "the fixer goes on with the agent of dev")

	report(t, e, task, "fixer", "", "DONE")
	advance(t, e, task, "")
	require.Equal(t, "build", task.Step)
	assert.Equal(t, pipeline.ResumeNew, launches(t, e, task)[0].Resume, "the task has left the nested workflow in between")

	again := launches(t, e, task)[0].BriefPath
	report(t, e, task, "dev", "", "AGAIN")
	advance(t, e, task, "")
	assert.Equal(t, again, launches(t, e, task)[0].Resume)
}

func TestLaunchesOfAStepRefuseASlotWithoutAModelAndNamesThatCollide(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)

	e.Settings.Models = models("dev: opus")
	_, err := e.Launches(task)
	assert.ErrorContains(t, err, `no models configured for role "writer"`)

	e.Settings.Models = models("default: opus; dev: x, x.md")
	_, err = e.Launches(task)
	assert.ErrorContains(t, err, "must not end in .md")
}

func TestModelNamesOneLaunchOfASlot(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)
	e.Settings.Models = models("default: opus; dev: opus high, opus low, neon max")

	for model, want := range map[string]string{"opus low": "opus low", "neon": "neon max", "neon max": "neon max"} {
		l, err := e.Launch(task, "dev", model)
		require.NoError(t, err, model)
		assert.Equal(t, want, l.Model.String())
	}
	for model, want := range map[string]string{
		"":     "--model is required: choose one of opus high, opus low, neon max",
		"opus": `"opus" is not one of opus high, opus low, neon max`,
	} {
		_, err := e.Launch(task, "dev", model)
		assert.ErrorContains(t, err, want)
	}
}

func TestAReportRecordsWhatTheLaunchSaid(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)
	now := time.Now()

	got, err := e.Report(context.Background(), task, pipeline.Report{Slot: "dev", Outcome: pipeline.Cannot, Reason: "no access"}, now)

	require.NoError(t, err)
	l := launches(t, e, task)[0]
	assert.Equal(t, pipeline.LaunchReport{
		Seq: 1, Slot: "dev", Attempt: 1, Role: "dev", Model: "opus", BriefPath: l.BriefPath, AnswerPath: l.AnswerPath,
		Outcome: pipeline.Cannot, Reason: "no access", ReportedAt: now,
	}, got)
	assert.Equal(t, []pipeline.LaunchReport{got}, task.CurrentVisit().Reports)
}

func TestARelaunchTakesTheAnswerOfTheEarlierAttemptBack(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)
	first := report(t, e, task, "dev", "", "DONE")
	require.Equal(t, map[string][]string{"build": {first.AnswerPath}}, task.AnswersByStep())

	_, err := e.Relaunch(task, "dev", "")

	require.NoError(t, err)
	assert.Empty(t, task.AnswersByStep())
}

func TestASlotDownToOneModelKeepsTheReportOfThatModel(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)
	e.Settings.Models = models("default: opus; dev: A, B")
	report(t, e, task, "dev", "A", "DONE")
	_, err := e.Relaunch(task, "dev", "B")
	require.NoError(t, err)

	e.Settings.Models = models("default: opus; dev: A")
	assert.True(t, launches(t, e, task)[0].Reported())
}

func TestAReportIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*pipeline.Task)
		report  pipeline.Report
		want    string
	}{
		"twice": {
			func(task *pipeline.Task) {
				task.Visits[0].Reports = []pipeline.LaunchReport{{Seq: 1, Slot: "dev", Attempt: 1, Model: "opus", Outcome: "DONE"}}
			},
			pipeline.Report{Slot: "dev", Outcome: "DONE"}, "run lgtm task relaunch T dev first",
		},
		"over the answer of another slot": {
			func(task *pipeline.Task) {
				task.Visits[0].Reports = []pipeline.LaunchReport{
					{Seq: 1, Slot: "dev", Attempt: 1, Model: "opus", AnswerPath: "/answers/1-DEV.md"},
					{Seq: 1, Slot: "other", Attempt: 1, AnswerPath: "/answers/1-dev.md", Outcome: "DONE"},
				}
			},
			pipeline.Report{Slot: "dev", Outcome: "DONE"}, `collides with slot "other"`,
		},
		"by a slot the step does not seat": {nil, pipeline.Report{Slot: "qa", Outcome: "DONE"}, `task T: slot "qa" is not seated`},
		"with an undeclared outcome":       {nil, pipeline.Report{Slot: "dev", Outcome: "BOGUS"}, "not declared"},
		"to a workflow that does not exist": {
			nil, pipeline.Report{Slot: "dev", Outcome: workflow.ReroutedOutcome, Reroute: "nowhere"}, `"nowhere" not found`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := featureEnv(t)
			task := start(t, e)
			if tc.prepare != nil {
				tc.prepare(task)
			}
			_, err := e.Report(context.Background(), task, tc.report, time.Now())
			assert.ErrorContains(t, err, tc.want)
		})
	}
}
