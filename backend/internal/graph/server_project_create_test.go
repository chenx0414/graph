package graph

// graph:table-writes-exempt: a test seeds the projects and tasks it reads

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seedProjectCreateFixture(t *testing.T) *fleetFixture {
	t.Helper()
	fixture := seedFleetFixture(t)
	configPath := filepath.Join(t.TempDir(), "graph.config.json")
	document := map[string]any{
		"version":  1,
		"revision": 0,
		"projects": []any{
			map[string]any{"id": "p1", "root": "/tmp/p1"},
			map[string]any{"id": "global-workspace", "root": "/tmp/global"},
		},
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode config: %v", err)
	}
	if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	store := OpenConfigStore(configPath)
	live := CreateLiveConfig(LiveConfigOptions{Initial: LiveConfigInitial{
		Config:   GraphConfig{Projects: []ProjectConfig{{Id: "p1", Root: "/tmp/p1"}, {Id: "global-workspace", Root: "/tmp/global"}}},
		Revision: 0,
	}})
	fixture.app.options.ConfigStore = store
	fixture.app.options.AppServices = &AppServices{
		ApplyConfig: func(candidate any, expectedRevision int) any {
			verdict := live.Check(configFromProjects(candidate), expectedRevision)
			if !verdict.Applied {
				return ApplyConfigResult{Applied: false, Reason: verdict.Reason}
			}
			saved := store.Save(candidate, expectedRevision, nil, nil)
			refreshed := CreateLiveConfig(LiveConfigOptions{Initial: LiveConfigInitial{
				Config: configFromProjects(candidate), Revision: saved.Revision,
			}})
			fixture.app.runtime.live = &TaskRuntimeLive{
				Revision: refreshed.Revision, Config: refreshed.Config, Entries: refreshed.Entries,
				Projects: refreshed.Projects,
			}
			return ApplyConfigResult{Applied: saved.Applied, Revision: saved.Revision}
		},
	}
	fixture.app.runtime.live = &TaskRuntimeLive{
		Revision: live.Revision, Config: live.Config, Entries: live.Entries,
		Projects: live.Projects,
	}
	fixture.app.runtime.git = NewGitIntegration(fixture.store, t.TempDir())
	return fixture
}

func (fixture *fleetFixture) createProject(t *testing.T, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode body: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader(string(payload)))
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: fixture.app.session})
	request.Header.Set("Origin", "http://127.0.0.1:57970")
	recorder := httptest.NewRecorder()
	fixture.app.ServeHTTP(recorder, request)
	return recorder
}

func TestCreatingAProjectInAnEmptyDirectory(t *testing.T) {
	fixture := seedProjectCreateFixture(t)
	root := filepath.Join(t.TempDir(), "fresh-project")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	recorder := fixture.createProject(t, map[string]any{
		"root": root, "name": "fresh-project", "requestId": "create-1",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST /api/projects -> %d %s", recorder.Code, recorder.Body.String())
	}
	var answer map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if id := kernelString(answer["projectId"]); id != "fresh-project" {
		t.Fatalf("the project id is the name, got %q", id)
	}
	row := kernelRow(fixture.store.Db, "SELECT root FROM projects WHERE id='fresh-project'")
	if row == nil {
		t.Fatal("the project is registered")
	}
	if got := kernelString(row["root"]); got != root {
		t.Fatalf("the project root is stored as given, got %q want %q", got, root)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Fatalf("the empty directory became a repository: %v", err)
	}
	if head := RevParse(root, "HEAD"); head == nil {
		t.Fatal("the repository has a baseline commit")
	}
	if thread := kernelRow(fixture.store.Db, "SELECT id FROM conversations WHERE project_id='fresh-project' AND role='project'"); thread == nil {
		t.Fatal("the project has a supervisor thread")
	}
}

func TestCreatingAProjectInAnExistingRepository(t *testing.T) {
	fixture := seedProjectCreateFixture(t)
	root := filepath.Join(t.TempDir(), "existing-repo")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if result := Git(root, []string{"init", "-b", "main"}, nil, nil); result.Code != 0 {
		t.Fatalf("init: %s", result.Stderr)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if result := Git(root, []string{"add", "."}, nil, nil); result.Code != 0 {
		t.Fatalf("add: %s", result.Stderr)
	}
	if result := Git(root, []string{"commit", "-m", "existing history"}, nil, nil); result.Code != 0 {
		t.Fatalf("commit: %s", result.Stderr)
	}
	headBefore := RevParse(root, "HEAD")
	if headBefore == nil {
		t.Fatal("the fixture repository has a commit")
	}
	commitsBefore := Git(root, []string{"rev-list", "--count", "HEAD"}, nil, nil).Stdout

	recorder := fixture.createProject(t, map[string]any{
		"root": root, "name": "existing-repo", "requestId": "create-2",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST /api/projects -> %d %s", recorder.Code, recorder.Body.String())
	}
	headAfter := RevParse(root, "HEAD")
	if headAfter == nil || *headAfter != *headBefore {
		t.Fatalf("the existing history is kept, HEAD %v became %v", headBefore, headAfter)
	}
	if commitsAfter := Git(root, []string{"rev-list", "--count", "HEAD"}, nil, nil).Stdout; commitsAfter != commitsBefore {
		t.Fatalf("no baseline commit is added, %s commits became %s", commitsBefore, commitsAfter)
	}
	if subject := Git(root, []string{"log", "-1", "--format=%s"}, nil, nil).Stdout; subject != "existing history" {
		t.Fatalf("the head commit is untouched, got %q", subject)
	}
}

func TestCreatingAProjectRefusesAnAlreadyRegisteredRoot(t *testing.T) {
	fixture := seedFleetFixture(t)
	recorder := fixture.createProject(t, map[string]any{
		"root": "/tmp/p1", "name": "another-name", "requestId": "create-3",
	})
	if recorder.Code == http.StatusOK {
		t.Fatalf("a registered root is refused, got %s", recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "already") {
		t.Fatalf("the refusal names the clash, got %s", recorder.Body.String())
	}
}

func TestCreatingAProjectRefusesADuplicateName(t *testing.T) {
	fixture := seedProjectCreateFixture(t)
	root := filepath.Join(t.TempDir(), "dup-name")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	recorder := fixture.createProject(t, map[string]any{
		"root": root, "name": "p1", "requestId": "create-4",
	})
	if recorder.Code == http.StatusOK {
		t.Fatalf("a duplicate project name is refused, got %s", recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "already") {
		t.Fatalf("the refusal names the clash, got %s", recorder.Body.String())
	}
}

func TestCreatingAProjectRefusesBadPaths(t *testing.T) {
	fixture := seedFleetFixture(t)
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	for _, scenario := range []struct {
		name  string
		root  string
		words string
	}{
		{"a file", file, "directory"},
		{"relative path", "relative/project", "absolute"},
		{"empty", "", "required"},
	} {
		recorder := fixture.createProject(t, map[string]any{
			"root": scenario.root, "name": "bad-" + strings.ReplaceAll(scenario.name, " ", "-"), "requestId": "create-bad",
		})
		if recorder.Code == http.StatusOK {
			t.Fatalf("%s: must be refused, got %s", scenario.name, recorder.Body.String())
		}
		if !strings.Contains(recorder.Body.String(), scenario.words) {
			t.Fatalf("%s: the refusal explains itself, got %s", scenario.name, recorder.Body.String())
		}
		if row := kernelRow(fixture.store.Db, "SELECT id FROM projects WHERE id=?", "bad-"+strings.ReplaceAll(scenario.name, " ", "-")); row != nil {
			t.Fatalf("%s: a refused project leaves no registration", scenario.name)
		}
	}
}

func TestCreatingAProjectRequiresALocalOrigin(t *testing.T) {
	fixture := seedFleetFixture(t)
	root := filepath.Join(t.TempDir(), "no-origin")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	payload, _ := json.Marshal(map[string]any{"root": root, "name": "no-origin", "requestId": "create-5"})
	request := httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader(string(payload)))
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: fixture.app.session})
	recorder := httptest.NewRecorder()
	fixture.app.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusOK {
		t.Fatalf("a write without a local origin is refused, got %s", recorder.Body.String())
	}
}

func configFromProjects(document any) GraphConfig {
	record, _ := document.(map[string]any)
	projects := []ProjectConfig{}
	if list, ok := record["projects"].([]any); ok {
		for _, item := range list {
			entry, _ := item.(map[string]any)
			id, _ := entry["id"].(string)
			root, _ := entry["root"].(string)
			projects = append(projects, ProjectConfig{Id: id, Root: root})
		}
	}
	return GraphConfig{Projects: projects}
}

func TestCreatingTheSameProjectTwiceReplaysTheReceipt(t *testing.T) {
	fixture := seedProjectCreateFixture(t)
	root := filepath.Join(t.TempDir(), "replayed")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := map[string]any{"root": root, "name": "replayed", "requestId": "create-replay"}
	first := fixture.createProject(t, body)
	if first.Code != http.StatusOK {
		t.Fatalf("the first create succeeds, got %d %s", first.Code, first.Body.String())
	}
	second := fixture.createProject(t, body)
	if second.Code != http.StatusOK {
		t.Fatalf("the replay answers with the same receipt, got %d %s", second.Code, second.Body.String())
	}
	var firstReceipt, secondReceipt map[string]any
	if err := json.Unmarshal(first.Body.Bytes(), &firstReceipt); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondReceipt); err != nil {
		t.Fatalf("decode replay: %v", err)
	}
	if CanonicalJSON(firstReceipt) != CanonicalJSON(secondReceipt) {
		t.Fatalf("the replay is the stored receipt, got %v want %v", secondReceipt, firstReceipt)
	}
	threads := kernelRows(fixture.store.Db, "SELECT id FROM conversations WHERE project_id='replayed'")
	if len(threads) != 1 {
		t.Fatalf("a replay opens one thread, got %d", len(threads))
	}
}

func TestRefusingADuplicateNameLeavesNoDirectoryBehind(t *testing.T) {
	fixture := seedProjectCreateFixture(t)
	root := filepath.Join(t.TempDir(), "would-be-dir")
	recorder := fixture.createProject(t, map[string]any{
		"root": root, "name": "p1", "requestId": "create-dup-dir",
	})
	if recorder.Code == http.StatusOK {
		t.Fatalf("a duplicate name is refused, got %s", recorder.Body.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("a refused create leaves no directory, stat err %v", err)
	}
}
