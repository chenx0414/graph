package graph

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

const journalEntryLimit = 200

const journalSummaryLimit = 240

const journalPerKindLimit = 40

func journalSampleQuery() string {
	types := make([]string, 0, len(journalEntryKinds))
	for eventType := range journalEntryKinds {
		types = append(types, eventType)
	}
	sort.Strings(types)
	arms := make([]string, 0, len(types))
	for _, eventType := range types {
		arms = append(arms, `SELECT cursor,type,data,timestamp,projectId,conversationId,taskId,conversationTitle FROM (
    SELECT e.cursor,e.type,e.data,e.timestamp,
      COALESCE(t.project_id,'') AS projectId, COALESCE(t.conversation_id,'') AS conversationId,
      COALESCE(t.id,'') AS taskId, COALESCE(c.title,'') AS conversationTitle
    FROM events e
    LEFT JOIN tasks t ON t.id=e.task_id
    LEFT JOIN conversations c ON c.id=t.conversation_id
    WHERE e.type='`+eventType+`' ORDER BY e.cursor DESC LIMIT `+itoa(journalPerKindLimit)+`)`)
	}
	return strings.Join(arms, " UNION ALL ")
}

type journalEntry struct {
	Cursor            int64  `json:"cursor"`
	Kind              string `json:"kind"`
	Type              string `json:"type"`
	At                int64  `json:"at"`
	ProjectID         string `json:"projectId"`
	ProjectName       string `json:"projectName"`
	Conversation      string `json:"conversationId"`
	ConversationTitle string `json:"conversationTitle"`
	TaskID            string `json:"taskId"`
	NodeID            string `json:"nodeId"`
	Summary           string `json:"summary"`
}

type journalView struct {
	Entries          []journalEntry   `json:"entries"`
	ActiveOperations int              `json:"activeOperations"`
	Truncated        bool             `json:"truncated"`
	Projects         []journalProject `json:"projects"`
}

type journalProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var journalEntryKinds = map[string]string{
	"operation.dispatched":        "operation",
	"operation.result":            "operation",
	"operation.abandoned":         "operation",
	"operation.intent":            "operation",
	"operation.recovery_bypassed": "operation",
	"operation.not_sent":          "operation",
	"graph.tool.settled":          "tool",
	"problem.parked":              "problem",
	"question.opened":             "problem",
	"rsi.change":                  "change",
	"conversation.created":        "conversation",
	"conversation.archived":       "conversation",
	"work.created":                "work",
	"work.delegated":              "work",
	"work.graph.confirmed":        "work",
	"task.created":                "work",
	"node.entry":                  "node",
	"graph.node.started":          "node",
	"graph.execution.waiting":     "node",
}

func (app *GraphApp) serveJournal(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, app.runtime.Journal(r.URL.Query().Get("projectId"), r.URL.Query().Get("kind")))
}

func (runtime *TaskRuntime) Journal(projectID, kind string) journalView {
	runtime.ensureOpen()
	view := journalView{Entries: []journalEntry{}, Projects: []journalProject{}}
	rows := kernelRows(runtime.store.Db, journalSampleQuery())
	sort.Slice(rows, func(left, right int) bool {
		return kernelInt(rows[left]["cursor"]) > kernelInt(rows[right]["cursor"])
	})
	seenOperations := map[string]bool{}
	for _, row := range rows {
		entryKind := journalEntryKinds[kernelString(row["type"])]
		if entryKind == "" {
			continue
		}
		if kind != "" && entryKind != kind {
			continue
		}
		projectIDValue := kernelString(row["projectId"])
		if projectID != "" && projectIDValue != projectID {
			continue
		}
		if operationID := journalOperationID(entryKind, kernelString(row["data"])); operationID != "" {
			if seenOperations[operationID] {
				continue
			}
			seenOperations[operationID] = true
		}
		if len(view.Entries) >= journalEntryLimit {
			view.Truncated = true
			break
		}
		view.Entries = append(view.Entries, journalEntry{
			Cursor:            int64(kernelInt(row["cursor"])),
			Kind:              entryKind,
			Type:              kernelString(row["type"]),
			At:                int64(kernelInt(row["timestamp"])),
			ProjectID:         projectIDValue,
			ProjectName:       journalProjectName(projectIDValue, kernelString(row["conversationTitle"])),
			Conversation:      kernelString(row["conversationId"]),
			ConversationTitle: kernelString(row["conversationTitle"]),
			TaskID:            kernelString(row["taskId"]),
			NodeID:            journalNodeOf(kernelString(row["data"])),
			Summary:           journalSummary(kernelString(row["type"]), kernelString(row["data"])),
		})
	}
	view.ActiveOperations = journalInt(kernelRow(runtime.store.Db,
		"SELECT COUNT(*) AS n FROM operations WHERE state IN ('dispatched','intent')")["n"])
	view.Projects = journalProjects(runtime.store.Db)
	return view
}

func journalSummary(eventType, data string) string {
	payload := map[string]any{}
	_ = json.Unmarshal([]byte(data), &payload)
	text := func(keys ...string) string {
		for _, key := range keys {
			if value, ok := payload[key].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	switch eventType {
	case "problem.parked", "question.opened":
		if line := journalTrim(text("summary", "kind", "requestType")); line != "" {
			return line
		}
		return eventType
	case "operation.dispatched", "operation.intent", "operation.abandoned", "operation.not_sent",
		"operation.recovery_bypassed", "operation.result":
		operationID := journalTrim(text("operationId"))
		if operationID == "" {
			operationID = eventType
		}
		if reason := journalTrim(text("reason", "outcome")); reason != "" {
			return "operation " + operationID + " · " + reason
		}
		return "operation " + operationID
	case "rsi.change":
		if title := journalTrim(text("title")); title != "" {
			return title
		}
		return eventType
	case "conversation.created", "conversation.archived":
		if title := journalTrim(text("title")); title != "" {
			return title
		}
		return eventType
	case "graph.tool.settled":
		if node := journalTrim(text("nodeId")); node != "" {
			return "工具调用 · " + node
		}
		return eventType
	default:
		if line := journalTrim(text("summary", "reason", "title", "nodeId", "operationId")); line != "" {
			return line
		}
		return eventType
	}
}

func journalOperationID(kind, data string) string {
	if kind != "operation" {
		return ""
	}
	payload := map[string]any{}
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		return ""
	}
	operationID, _ := payload["operationId"].(string)
	return strings.TrimSpace(operationID)
}

func journalNodeOf(data string) string {
	payload := map[string]any{}
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		return ""
	}
	if node, ok := payload["nodeId"].(string); ok {
		return node
	}
	return ""
}

func journalTrim(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	if len([]rune(text)) > journalSummaryLimit {
		return string([]rune(text)[:journalSummaryLimit]) + "…"
	}
	return text
}

func journalProjects(db sqlDB) []journalProject {
	projects := []journalProject{}
	for _, row := range kernelRows(db, "SELECT id FROM projects WHERE id NOT LIKE 'child:%' ORDER BY id") {
		id := kernelString(row["id"])
		projects = append(projects, journalProject{ID: id, Name: id})
	}
	return projects
}

func journalProjectName(projectID, conversationTitle string) string {
	if strings.HasPrefix(projectID, "conversation:") {
		if title := strings.TrimSpace(conversationTitle); title != "" {
			return title
		}
		return "新对话"
	}
	if strings.TrimSpace(projectID) == "" {
		return "主控"
	}
	return projectID
}

func journalInt(value any) int {
	return int(kernelInt(value))
}

func journalTypeList() string {
	types := make([]string, 0, len(journalEntryKinds))
	for eventType := range journalEntryKinds {
		types = append(types, "'"+eventType+"'")
	}
	sort.Strings(types)
	return strings.Join(types, ",")
}
