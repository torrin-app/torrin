package server

import (
	"testing"

	"github.com/torrin-app/torrin/shared/jobs"
)

func TestBuildTreeListsRegisteredStubsAsOnDemand(t *testing.T) {
	job := &jobs.Job{
		InfoHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Name:     "Some.Movie.2024.1080p",
		Status:   jobs.StatusRegistered,
		Files:    []jobs.File{{Index: 0, Name: "Some.Movie.2024.1080p.mkv", Size: 1234}},
	}
	root := buildTree([]*jobs.Job{job}, nil)
	if len(root.children) != 1 {
		t.Fatalf("want 1 release folder, got %d", len(root.children))
	}
	folder := root.children[0]
	if len(folder.children) != 1 {
		t.Fatalf("want 1 stub file, got %d", len(folder.children))
	}
	f := folder.children[0]
	if !f.ondemand {
		t.Fatal("registered stub file must be marked ondemand")
	}
	if f.size != 1234 {
		t.Fatalf("stub size = %d, want 1234", f.size)
	}
}
