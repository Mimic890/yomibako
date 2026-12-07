package main

import (
	"testing"

	"github.com/Mimic890/yomibako/internal/pipeline"
)

func TestSafeName(t *testing.T) {
	if got := pipeline.SafeName("  a/b:c  "); got != "a-b-c" {
		t.Errorf("safeName = %q", got)
	}
	if got := pipeline.SafeName("   "); got != "book" {
		t.Errorf("safeName of blank = %q", got)
	}
}

func TestSplitLabels(t *testing.T) {
	if got := splitLabels(""); got != nil {
		t.Errorf("splitLabels of empty = %v", got)
	}
	if got := splitLabels("1-5,7"); len(got) != 2 || got[0] != "1-5" || got[1] != "7" {
		t.Errorf("splitLabels = %v", got)
	}
}

func TestReorderArgs(t *testing.T) {
	got := reorderArgs([]string{"https://ranobelib.me/ru/book/1--x", "--all"})
	if len(got) != 2 || got[0] != "--all" || got[1] != "https://ranobelib.me/ru/book/1--x" {
		t.Fatalf("reorderArgs = %v", got)
	}
}
