package providers

import "testing"

func names(ps []Provider) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name()
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSystemOrdersTorBoxFirst(t *testing.T) {
	got := names(System("tb", "rd", "ad", "", ""))
	if want := []string{"torbox", "realdebrid", "alldebrid"}; !eq(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestSystemSkipsEmptyAndUserDuplicates(t *testing.T) {
	got := names(System("tb", "rd", "", "tb", "other"))
	if want := []string{"realdebrid"}; !eq(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
