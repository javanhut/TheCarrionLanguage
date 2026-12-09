package object

import (
	"slices"
	"testing"
)

func TestFindSimilarNamesDedupesAndOrders(t *testing.T) {
	// "os" arrives twice (two scopes); ties at distance 1 sort by name.
	got := FindSimilarNames("oss", []string{"os", "abs", "os", "OS", "zzz"}, 2)
	want := []string{"OS", "os", "abs"}
	if !slices.Equal(got, want) {
		t.Fatalf("FindSimilarNames = %v, want %v", got, want)
	}
}
