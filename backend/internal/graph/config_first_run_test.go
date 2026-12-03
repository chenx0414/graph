package graph

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnUnconfiguredInstallStartsWithNoModels(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"version":1,"revision":0,"firstRun":true,"credentials":{},"models":{"entries":[]}}`), &raw); err != nil {
		t.Fatal(err)
	}
	config := ParseGraphConfig(raw, "graph.config.json")
	if config.Models == nil || len(config.Models.Entries) != 0 {
		t.Fatalf("an unconfigured install carries no models, got %+v", config.Models)
	}
}

func TestAConfiguredInstallStillNeedsAModel(t *testing.T) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("a configured install without models must be refused")
		}
		if !strings.Contains(panicMessage(recovered), "models.entries must not be empty") {
			t.Fatalf("the refusal names the empty models, got %v", recovered)
		}
	}()
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"version":1,"revision":1,"credentials":{},"models":{"entries":[]}}`), &raw); err != nil {
		t.Fatal(err)
	}
	ParseGraphConfig(raw, "graph.config.json")
}
