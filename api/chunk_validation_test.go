package api

import (
	"strconv"
	"testing"
)

func TestChunkGeometry(t *testing.T) {
	cases := []struct {
		name           string
		index, count   int
		chunk, total   string
		actual, offset int64
		valid          bool
	}{
		{"first", 0, 3, "5", "12", 5, 0, true},
		{"second", 1, 3, "5", "12", 5, 5, true},
		{"last", 2, 3, "5", "12", 2, 10, true},
		{"empty", 0, 1, "5", "0", 0, 0, true},
		{"exact-multiple", 1, 2, "5", "10", 5, 5, true},
		{"truncated", 0, 3, "5", "12", 4, 0, false},
		{"overlong", 2, 3, "5", "12", 3, 0, false},
		{"wrong-count", 0, 2, "5", "12", 5, 0, false},
		{"negative-index", -1, 3, "5", "12", 5, 0, false},
		{"bad-index", 3, 3, "5", "12", 5, 0, false},
		{"negative-total", 0, 1, "5", "-1", 0, 0, false},
		{"zero-chunk-size", 0, 1, "0", "0", 0, 0, false},
		{"huge-chunk", 0, 1, strconv.FormatInt(maxUploadChunkSize+1, 10), "12", 12, 0, false},
		{"missing-total", 0, 1, "5", "", 1, 0, false},
		{"overflow", 0, 1, "5", "9223372036854775808", 1, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			offset, _, _, err := validateChunkGeometry(tc.index, tc.count, tc.chunk, tc.total, tc.actual)
			if (err == nil) != tc.valid || tc.valid && offset != tc.offset {
				t.Fatalf("offset=%d err=%v, want offset=%d valid=%t", offset, err, tc.offset, tc.valid)
			}
		})
	}
}
func TestUploadTaskIDRejectsGlobAndTraversal(t *testing.T) {
	for _, id := range []string{"", "*", "?", "[a]", "../x", "a/b", `a\b`, "a.b", "a x"} {
		if validUploadTaskID(id) {
			t.Errorf("unsafe ID accepted: %q", id)
		}
	}
	for _, id := range []string{"2f51dcae-e6fc-4ca3-853b-ecff601f5831", "torrent_12345678", "task_1"} {
		if !validUploadTaskID(id) {
			t.Errorf("safe ID rejected: %q", id)
		}
	}
}
