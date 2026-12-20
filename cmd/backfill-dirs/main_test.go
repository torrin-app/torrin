package main

import (
	"testing"

	"github.com/torrin-app/torrin/shared/jobs"
)

func TestMapDirsStripsRootKeepsSubdir(t *testing.T) {
	stored := []jobs.File{
		{Name: "S09E10.mkv", Size: 100},
		{Name: "Interview.mkv", Size: 50},
		{Name: "loose.mkv", Size: 70},
	}
	tfiles := []tfile{
		{name: "Curb Season 1-10/Season 9/S09E10.mkv", size: 100},
		{name: "Curb Season 1-10/Featurettes/Season 1/Interview.mkv", size: 50},
		{name: "Curb Season 1-10/loose.mkv", size: 70},
	}
	dirs := mapDirs(stored, tfiles)
	if dirs == nil {
		t.Fatal("expected folders, got nil")
	}
	want := []string{"Season 9", "Featurettes/Season 1", ""}
	for i, w := range want {
		if dirs[i] != w {
			t.Fatalf("file %d: got %q want %q", i, dirs[i], w)
		}
	}
}

func TestMapDirsFlatTorrentReturnsNil(t *testing.T) {
	stored := []jobs.File{{Name: "a.mkv", Size: 1}, {Name: "b.mkv", Size: 2}}
	tfiles := []tfile{{name: "Pack/a.mkv", size: 1}, {name: "Pack/b.mkv", size: 2}}
	if got := mapDirs(stored, tfiles); got != nil {
		t.Fatalf("flat torrent should yield nil, got %v", got)
	}
}

func TestCommonRootNoShared(t *testing.T) {
	if r := commonRoot([]string{"a/x.mkv", "b/y.mkv"}); r != "" {
		t.Fatalf("got %q want empty", r)
	}
	if r := commonRoot([]string{"root/x.mkv", "root/sub/y.mkv"}); r != "root/" {
		t.Fatalf("got %q want root/", r)
	}
}
