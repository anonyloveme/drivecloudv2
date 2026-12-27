package authevidence

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func fixtureSource() Source {
	return Source{Dir: "/protected/data", Name: "database.db", Directory: FileID{1, 2}, Files: [4]FileID{{1, 3}, {1, 4}, {}, {1, 5}}, DirectoryStamp: DirectoryStamp{1, 1, 1, 1}}
}
func TestRequiredFileIdentityAndCanonicalLease(t *testing.T) {
	s := fixtureSource()
	abs, e := filepath.Abs("fixture-data")
	if e != nil {
		t.Fatal(e)
	}
	s.Dir = abs
	if !s.Valid() {
		t.Fatal("valid source")
	}
	r := s.Request("fixture-session", false)
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	var v Request
	if json.Unmarshal(raw, &v) != nil || v.Source(s.Dir) != s {
		t.Fatal("lease did not retain required identity")
	}
	for _, mut := range []func(*Source){func(s *Source) { s.Files[0] = FileID{} }, func(s *Source) { s.Files[1] = FileID{1, 0} }, func(s *Source) { s.Files[1] = s.Files[0] }, func(s *Source) { s.Files[0].Dev = 9 }, func(s *Source) { s.Files[1] = s.Directory }, func(s *Source) { s.DirectoryStamp.CtimeNsec = 1000000000 }, func(s *Source) { s.Name = "../x.db" }} {
		v := s
		mut(&v)
		if v.Valid() {
			t.Fatal("invalid source accepted")
		}
	}
}
