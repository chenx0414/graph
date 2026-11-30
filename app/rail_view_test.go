package main

import (
	"testing"
)

// The rail used to hold exactly six modules. The Agent Journal is the seventh and
// the count is what this guards: a module that grows a rail entry has to say so
// here rather than appear by accident.
func TestTheRailNoLongerOffersHistoryOrConversationPages(t *testing.T) {
	if len(railItems) != 7 {
		t.Fatalf("the rail keeps seven module entries, got %d", len(railItems))
	}
	journal := false
	for _, item := range railItems {
		if item.kind == journalPageID {
			journal = true
		}
	}
	if !journal {
		t.Fatalf("the rail offers the journal, items %+v", railItems)
	}
	providers := false
	assemblies := false
	for _, item := range railItems {
		if item.kind == "providers" {
			providers = true
		}
		if item.kind == "assemblies" {
			assemblies = true
		}
	}
	if !providers {
		t.Fatal("the rail offers the providers page")
	}
	if !assemblies {
		t.Fatal("the rail offers the assembly page")
	}
	for _, item := range railItems {
		if item.kind == "graph" {
			t.Fatal("the rail no longer offers the graph canvas")
		}
		if item.kind == "history" || item.kind == "conversation" || item.kind == "overview" || item.kind == "insights" {
			t.Fatalf("the rail still offers %q", item.kind)
		}
	}
}
