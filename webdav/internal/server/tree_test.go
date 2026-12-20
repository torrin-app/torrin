package server

import (
	"testing"

	"github.com/torrin-app/torrin/shared/jobs"
)

func TestBuildTreeNestsByDir(t *testing.T) {
	job := &jobs.Job{
		InfoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Name:     "MyShow",
		Status:   jobs.StatusComplete,
		Files: []jobs.File{
			{Index: 0, Name: "ep01.mkv", Size: 100, Dir: "Season 1"},
			{Index: 1, Name: "ep02.mkv", Size: 200, Dir: "Season 1"},
			{Index: 2, Name: "extras.mkv", Size: 10}, // root of the release, no Dir
		},
	}
	root := buildTree([]*jobs.Job{job}, nil)
	if len(root.index) != 1 {
		t.Fatalf("want one release folder, got %d", len(root.index))
	}
	var folder *node
	for _, f := range root.index {
		folder = f
	}
	season := folder.index["Season 1"]
	if season == nil || !season.dir {
		t.Fatalf("Season 1 subfolder missing; folder keys=%v", nodeKeys(folder.index))
	}
	if len(season.index) != 2 {
		t.Errorf("Season 1 should hold 2 episodes, got %d", len(season.index))
	}
	if folder.index["extras.mkv"] == nil {
		t.Error("a file with no sub-directory should stay at the release root")
	}
}

func nodeKeys(m map[string]*node) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
