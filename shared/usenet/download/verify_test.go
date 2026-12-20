package download

import (
	"context"
	"errors"
	"testing"
)

func TestSamplePointsAlwaysCoversHeaderAndTail(t *testing.T) {
	got := samplePoints(100, 3)
	want := []int{0, 49, 99}
	if len(got) != len(want) {
		t.Fatalf("len = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("samplePoints = %v, want %v", got, want)
		}
	}
	if one := samplePoints(100, 1); len(one) != 1 || one[0] != 0 {
		t.Errorf("single point should be the header, got %v", one)
	}
	if samplePoints(0, 3) != nil {
		t.Error("no segments should give no points")
	}
}

func TestVerifyFailsOnMissingHeader(t *testing.T) {
	segs := censusSegs(100)
	missing := errors.New("430 no such article")

	present := func(string) error { return nil }
	if !verify(context.Background(), present, segs, 3) {
		t.Error("all present should verify playable")
	}

	headerGone := func(id string) error {
		if id == "m0" {
			return missing
		}
		return nil
	}
	if verify(context.Background(), headerGone, segs, 3) {
		t.Error("a genuinely missing header must fail verification")
	}
}

func TestVerifyTreatsTransientAsPresent(t *testing.T) {
	segs := censusSegs(100)
	blip := func(string) error { return errors.New("connection reset by peer") }
	if !verify(context.Background(), blip, segs, 3) {
		t.Error("a transient fetch error must not fail a good release")
	}
}

func TestVerifyHeaderOnlyChecksFirst(t *testing.T) {
	segs := censusSegs(100)
	missing := errors.New("430 gone")

	lastGone := func(id string) error {
		if id == "m99" {
			return missing
		}
		return nil
	}
	if !verify(context.Background(), lastGone, segs, 1) {
		t.Error("header-only verify should pass when only a later article is missing")
	}

	headerGone := func(id string) error {
		if id == "m0" {
			return missing
		}
		return nil
	}
	if verify(context.Background(), headerGone, segs, 1) {
		t.Error("header-only verify must fail when the header article is missing")
	}
}

func TestVerifyEmptyIsPlayable(t *testing.T) {
	if !verify(context.Background(), func(string) error { return errors.New("430 gone") }, nil, 3) {
		t.Error("no segments to probe should not fail")
	}
}
