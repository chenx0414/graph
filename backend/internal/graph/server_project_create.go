package graph

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type projectCreateInput struct {
	Root      string
	Name      string
	RequestID string
}

func (app *GraphApp) serveProjectCreate(w http.ResponseWriter, r *http.Request) {
	body := appJSONBody(w, r)
	writeJSON(w, http.StatusOK, app.runtime.CreateProject(projectCreateInput{
		Root:      appBodyString(body, "root"),
		Name:      appBodyString(body, "name"),
		RequestID: appBodyString(body, "requestId"),
	}, app.appConfigDocument(), app.appConfigApply()))
}

func (app *GraphApp) appConfigDocument() any {
	store := app.appConfigStore()
	if store == nil || store.Path == "" {
		return nil
	}
	payload, err := os.ReadFile(store.Path)
	if err != nil {
		return nil
	}
	var document any
	if err := json.Unmarshal(payload, &document); err != nil {
		return nil
	}
	return document
}

func (app *GraphApp) appConfigApply() func(any, int) ApplyConfigResult {
	if app.options.AppServices == nil {
		return nil
	}
	return func(document any, expectedRevision int) ApplyConfigResult {
		applied, _ := app.options.AppServices.ApplyConfig(document, expectedRevision).(ApplyConfigResult)
		return applied
	}
}

func (runtime *TaskRuntime) CreateProject(input projectCreateInput, document any, apply func(any, int) ApplyConfigResult) any {
	runtime.ensureOpen()
	if strings.TrimSpace(input.RequestID) == "" {
		Raise("invalid_input", "A requestId is required")
	}
	previous := kernelRow(runtime.store.Db, "SELECT receipt FROM commands WHERE scope=? AND request_id=?", "project-create", input.RequestID)
	if previous != nil {
		return parseJSON(kernelString(previous["receipt"]))
	}
	root, name := projectCreateTarget(input.Root, input.Name)
	runtime.checkProjectRootFree(root)
	runtime.checkProjectNameFree(name)
	projectCreateDirectory(root)
	if document == nil || apply == nil {
		Raise("invalid_config", "The daemon was started without a configuration file")
	}
	updated, ok := projectCreateDocument(document, name, root)
	if !ok {
		Raise("invalid_config", "The configuration has no project list to add to")
	}
	runtime.store.Transaction(func(tx *TaskStore) any {
		tx.RegisterProject(name, root, "[]")
		return nil
	})
	applied := apply(updated, documentRevision(document))
	if !applied.Applied {
		reason := "the configuration refused it"
		if applied.Reason != nil && strings.TrimSpace(*applied.Reason) != "" {
			reason = *applied.Reason
		}
		Raise("invalid_input", "The project was not added: "+reason)
	}
	prepared := runtime.Prepare(TaskRuntimeProjectPrepareInput{ProjectId: name, RequestId: input.RequestID + "-prepare", Initialize: true, CreateBaseline: true})
	thread := runtime.OpenProjectThread(name, input.RequestID+"-thread")
	receipt := map[string]any{
		"projectId": name, "root": root, "preparation": prepared, "thread": thread,
	}
	runtime.store.Transaction(func(tx *TaskStore) any {
		tx.RecordCommand("project-create", input.RequestID, CanonicalJSON(map[string]any{"root": root, "name": name}), CanonicalJSON(receipt))
		return nil
	})
	runtime.store.Event(nil, "project.created", map[string]any{"projectId": name, "root": root})
	return receipt
}

func projectCreateTarget(rawRoot, rawName string) (string, string) {
	root := strings.TrimSpace(rawRoot)
	if root == "" {
		Raise("invalid_input", "A directory path is required")
	}
	if !filepath.IsAbs(root) {
		Raise("invalid_input", "The directory path must be absolute: "+root)
	}
	root = filepath.Clean(root)
	name := strings.TrimSpace(rawName)
	if name == "" {
		name = filepath.Base(root)
	}
	if strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		Raise("invalid_input", "The project name cannot contain a path separator: "+name)
	}
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		Raise("invalid_input", "That path is a file, not a directory: "+root)
	}
	return root, name
}

func projectCreateDirectory(root string) {
	if _, err := os.Stat(root); err == nil {
		return
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		Raise("invalid_input", "The directory cannot be created: "+err.Error())
	}
}

func (runtime *TaskRuntime) checkProjectRootFree(root string) {
	if row := kernelRow(runtime.store.Db, "SELECT id FROM projects WHERE root=?", root); row != nil {
		Raise("invalid_input", "That directory is already a project: "+kernelString(row["id"]))
	}
	for _, project := range runtime.configuredProjects() {
		if filepath.Clean(project.Root) == root {
			Raise("invalid_input", "That directory is already a project: "+project.Id)
		}
	}
}

func (runtime *TaskRuntime) checkProjectNameFree(name string) {
	if row := kernelRow(runtime.store.Db, "SELECT id FROM projects WHERE id=?", name); row != nil {
		Raise("invalid_input", "That project name already exists: "+name)
	}
	for _, project := range runtime.configuredProjects() {
		if project.Id == name {
			Raise("invalid_input", "That project name already exists: "+name)
		}
	}
	if row := kernelRow(runtime.store.Db, "SELECT id FROM conversations WHERE project_id=?", name); row != nil {
		Raise("invalid_input", "That project name already exists: "+name)
	}
}

func projectCreateDocument(document any, name, root string) (any, bool) {
	record, ok := document.(map[string]any)
	if !ok {
		return nil, false
	}
	existing, _ := record["projects"].([]any)
	next := append([]any{}, existing...)
	next = append(next, map[string]any{"id": name, "root": root})
	updated := map[string]any{}
	for key, value := range record {
		updated[key] = value
	}
	updated["projects"] = next
	return updated, true
}

func documentRevision(document any) int {
	record, ok := document.(map[string]any)
	if !ok {
		return 0
	}
	if revision, ok := record["revision"].(float64); ok {
		return int(revision)
	}
	return 0
}
