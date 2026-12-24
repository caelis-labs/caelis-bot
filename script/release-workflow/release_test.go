package releaseworkflow

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"go.yaml.in/yaml/v3"
)

type workflowJob struct {
	If          string            `yaml:"if"`
	Needs       any               `yaml:"needs"`
	Runner      string            `yaml:"runs-on"`
	Environment string            `yaml:"environment"`
	Env         map[string]string `yaml:"env"`
	Outputs     map[string]string `yaml:"outputs"`
	Steps       []struct {
		If   string            `yaml:"if"`
		Run  string            `yaml:"run"`
		Uses string            `yaml:"uses"`
		With map[string]string `yaml:"with"`
		Env  map[string]string `yaml:"env"`
	} `yaml:"steps"`
}

type jobResult struct {
	Result  string            `js:"result"`
	Outputs map[string]string `js:"outputs"`
}

// These conditions use shared JS/Actions syntax: boolean operators and string
// comparisons. Model Actions' default success check and direct needs context.
func evaluate(t *testing.T, vm *goja.Runtime, condition string) goja.Value {
	t.Helper()
	expr := strings.TrimSpace(condition)
	if expr == "" {
		expr = "success()"
	} else if strings.HasPrefix(expr, "${{") {
		expr = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(expr, "${{"), "}}"))
	}
	if !strings.Contains(expr, "cancelled()") && !strings.Contains(expr, "success()") && !strings.Contains(expr, "always()") {
		expr = "success() && (" + expr + ")"
	}
	value, err := vm.RunString(strings.ReplaceAll(expr, "needs.resume-source", "needs['resume-source']"))
	if err != nil {
		t.Fatalf("evaluating %s: %v", expr, err)
	}
	return value
}

func TestMacOSReleaseRoutes(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct{ Jobs map[string]workflowJob }
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	jobs := workflow.Jobs
	_, rest, found := strings.Cut(string(data), "\n  build:\n")
	build, _, end := strings.Cut(rest, "\n  package:\n")
	if !found || !end {
		t.Fatal("missing build or package job")
	}
	if !strings.HasPrefix(jobs["build"].Runner, "macos-") || strings.Contains(build, "secrets.") || strings.Contains(build, "continue-on-error") || !strings.Contains(build, "persist-credentials: false") {
		t.Fatal("native checks must block the macOS build without signing credentials")
	}
	if jobs["build"].Environment != "" || jobs["resume-source"].Environment != "" || jobs["package"].Environment != "macos-release" {
		t.Fatal("the macOS release environment must be scoped to package")
	}
	if !strings.HasPrefix(jobs["resume-source"].Runner, "ubuntu-") || !strings.HasPrefix(jobs["package"].Runner, "macos-") {
		t.Fatal("source recovery must gate the sole macOS packaging job from Ubuntu")
	}
	const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const main = "refs/heads/main"
	const repo = "caelis-labs/caelis-bot"
	const dispatch = "workflow_dispatch"
	for _, tc := range []struct {
		name, repo, ref, event, callerSHA, resumeID string
		failed, verified, public                    string
		cancelled, validateOnly                     bool
		want                                        []string
	}{
		{name: "normal reusable", repo: repo, ref: main, event: "push", callerSHA: sha, verified: "true", want: []string{"build", "package", "publish"}},
		{name: "normal dispatch", repo: repo, ref: main, event: dispatch, verified: "true", public: "true", want: []string{"build", "package", "publish", "r2"}},
		{name: "resume existing draft", repo: repo, ref: main, event: dispatch, resumeID: "123", verified: "true", want: []string{"resume-source", "build", "package", "publish"}},
		{name: "resume public release", repo: repo, ref: main, event: dispatch, resumeID: "123", verified: "true", public: "true", want: []string{"resume-source", "build", "package", "publish", "r2"}},
		{name: "resume reusable from dispatch", repo: repo, ref: main, event: dispatch, callerSHA: sha, resumeID: "123", verified: "true", public: "true", want: []string{"resume-source", "build", "package", "publish"}},
		{name: "invalid resume source or run", repo: repo, ref: main, event: dispatch, resumeID: "123", failed: "resume-source", want: []string{"resume-source"}},
		{name: "missing or invalid checkpoint", repo: repo, ref: main, event: dispatch, resumeID: "123", failed: "package", want: []string{"resume-source", "build", "package"}},
		{name: "failed native validation on resume", repo: repo, ref: main, event: dispatch, resumeID: "123", failed: "build", want: []string{"resume-source", "build"}},
		{name: "validate recovered draft", repo: repo, ref: main, event: dispatch, callerSHA: sha, validateOnly: true, want: []string{"build"}},
		{name: "failed normal build", repo: repo, ref: main, event: "push", failed: "build", want: []string{"build"}},
		{name: "unverified package", repo: repo, ref: main, event: dispatch, resumeID: "123", verified: "false", want: []string{"resume-source", "build", "package"}},
		{name: "failed package after verification", repo: repo, ref: main, event: dispatch, resumeID: "123", failed: "package", verified: "true", want: []string{"resume-source", "build", "package"}},
		{name: "failed publish after public readback", repo: repo, ref: main, event: dispatch, resumeID: "123", failed: "publish", verified: "true", public: "true", want: []string{"resume-source", "build", "package", "publish"}},
		{name: "cancelled resume", repo: repo, ref: main, event: dispatch, resumeID: "123", cancelled: true, want: []string{"resume-source"}},
		{name: "off main", repo: repo, ref: "refs/heads/topic", event: dispatch, resumeID: "123"},
		{name: "fork", repo: "fork/caelis-bot", ref: main, event: dispatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vm := goja.New()
			vm.SetFieldNameMapper(goja.TagFieldNameMapper("js", true))
			set := func(name string, value any) {
				t.Helper()
				if err := vm.Set(name, value); err != nil {
					t.Fatal(err)
				}
			}
			set("inputs", map[string]any{"validate_only": tc.validateOnly, "resume_run_id": tc.resumeID, "source": tc.callerSHA})
			set("github", map[string]string{"repository": tc.repo, "ref": tc.ref, "event_name": tc.event})
			set("cancelled", func() bool { return tc.cancelled })
			set("always", func() bool { return true })
			set("steps", map[string]any{"verify": map[string]any{"outputs": map[string]string{"verified": tc.verified}}})
			var ran []string
			results := map[string]jobResult{}
			for _, name := range []string{"resume-source", "build", "package", "publish", "r2"} {
				job, ok := jobs[name]
				if !ok {
					t.Fatalf("missing job %q", name)
				}
				dependencyResults := map[string]jobResult{}
				success := true
				addDependency := func(dependency string) {
					result, ok := results[dependency]
					if !ok {
						t.Fatalf("unexpected dependency %s for %s", dependency, name)
					}
					dependencyResults[dependency] = result
					success = success && result.Result == "success"
				}
				switch needs := job.Needs.(type) {
				case string:
					addDependency(needs)
				case []any:
					for _, dependency := range needs {
						addDependency(dependency.(string))
					}
				}
				set("needs", dependencyResults)
				set("success", func() bool { return success })
				if !evaluate(t, vm, job.If).ToBoolean() {
					results[name] = jobResult{Result: "skipped", Outputs: map[string]string{"sha": ""}}
					continue
				}
				ran = append(ran, name)
				set("success", func() bool { return true })
				outputs := map[string]string{}
				switch name {
				case "build":
					var commands []string
					for _, step := range job.Steps {
						if !evaluate(t, vm, step.If).ToBoolean() {
							continue
						}
						commands = append(commands, step.Run, step.With["name"])
					}
					executed := strings.Join(commands, "\n")
					previous := -1
					for _, command := range []string{
						"git checkout --detach", "node script/release-version.mjs", "npm ci",
						`bash "$RUNNER_TEMP/ci-macos-native.sh"`, `bash "$RUNNER_TEMP/ci-worker-report.sh"`,
						"make check-updater", "git diff --exit-code HEAD",
					} {
						index := strings.Index(executed, command)
						if index <= previous {
							t.Fatalf("missing or misplaced %s", command)
						}
						previous = index
					}
					for _, command := range []string{"make build", "unsigned-app"} {
						index := strings.Index(executed, command)
						if tc.resumeID != "" || tc.validateOnly {
							if index >= 0 {
								t.Fatalf("recovery executed %s", command)
							}
						} else if index <= previous {
							t.Fatalf("missing or premature %s", command)
						}
					}
					fallthrough
				case "resume-source":
					outputs["sha"] = sha
				case "package":
					source := evaluate(t, vm, job.Env["BOT_RELEASE_SOURCE_SHA"]).String()
					set("env", map[string]string{"BOT_RELEASE_SOURCE_SHA": source})
					outputs["sha"] = evaluate(t, vm, job.Outputs["sha"]).String()
					outputs["verified"] = tc.verified
					var unsignedDownloads, unsignedExtractions, checkpointDownloads int
					for _, step := range job.Steps {
						if !evaluate(t, vm, step.If).ToBoolean() {
							continue
						}
						if strings.Contains(step.Run, "ditto -x -k dist/unsigned-app.zip") {
							unsignedExtractions++
						}
						if !strings.HasPrefix(step.Uses, "actions/download-artifact@") {
							continue
						}
						switch step.With["name"] {
						case "unsigned-app":
							unsignedDownloads++
						case "notarization-checkpoint":
							checkpointDownloads++
							if evaluate(t, vm, step.With["run-id"]).String() != tc.resumeID || step.With["digest-mismatch"] != "error" {
								t.Fatal("resume must restore and verify the original run's artifact")
							}
						}
					}
					if (tc.resumeID == "" && (unsignedDownloads != 1 || unsignedExtractions != 1 || checkpointDownloads != 0)) ||
						(tc.resumeID != "" && (unsignedDownloads != 0 || unsignedExtractions != 0 || checkpointDownloads != 1)) {
						t.Fatalf("unexpected artifact path: unsigned downloads=%d extractions=%d checkpoint downloads=%d", unsignedDownloads, unsignedExtractions, checkpointDownloads)
					}
				case "publish":
					for _, step := range job.Steps {
						if strings.Contains(step.Run, "script/publication.mjs") && evaluate(t, vm, step.Env["BOT_RELEASE_SOURCE_SHA"]).String() == sha {
							outputs["public"] = tc.public
						}
					}
					if _, ok := outputs["public"]; !ok {
						t.Fatal("publish did not receive the immutable source SHA")
					}
				}
				result := "success"
				if tc.failed == name {
					result = "failure"
				}
				results[name] = jobResult{Result: result, Outputs: outputs}
			}
			if !reflect.DeepEqual(ran, tc.want) {
				t.Fatalf("jobs ran in order %v, want %v", ran, tc.want)
			}
		})
	}
}
