// Package authevidence carries only identities/metadata for the authoritative
// SQLite authorization source. It carries no database content or secret key.
package authevidence

import (
	"path/filepath"
	"regexp"
)

// FileID identifies one actual directory or regular file in a Linux mount.
// Zero means an absent optional sidecar, never an absent primary database.
type FileID struct {
	Dev uint64 `json:"device"`
	Ino uint64 `json:"inode"`
}

func (f FileID) valid() bool { return f.Dev != 0 && f.Ino != 0 }

type DirectoryStamp struct {
	CtimeSec  int64 `json:"ctime_sec"`
	CtimeNsec int64 `json:"ctime_nsec"`
	MtimeSec  int64 `json:"mtime_sec"`
	MtimeNsec int64 `json:"mtime_nsec"`
}

func (s DirectoryStamp) valid() bool {
	return s.CtimeSec > 0 && s.MtimeSec >= 0 && s.CtimeNsec >= 0 && s.CtimeNsec < 1000000000 && s.MtimeNsec >= 0 && s.MtimeNsec < 1000000000
}

// Source must be returned by the supervisor's trusted live-or-stopped runtime
// resolver. Files order is database, -wal, -shm, -journal. The directory change
// stamp detects rename/replacement (even replacement followed by restoration)
// while ordinary in-place WAL writes remain governed by SQLite snapshots.
type Source struct {
	Dir, Name      string
	Directory      FileID
	Files          [4]FileID
	DirectoryStamp DirectoryStamp
	Stopped        bool
}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,71}[.](sqlite|sqlite3|db)$`)

func (s Source) Valid() bool {
	if !filepath.IsAbs(s.Dir) || filepath.Clean(s.Dir) != s.Dir || s.Dir == filepath.Dir(s.Dir) || !namePattern.MatchString(s.Name) || !s.Directory.valid() || !s.DirectoryStamp.valid() || !s.Files[0].valid() {
		return false
	}
	seen := map[FileID]bool{s.Directory: true}
	for i, x := range s.Files {
		if i > 0 && x == (FileID{}) {
			continue
		}
		if !x.valid() || x.Dev != s.Directory.Dev || seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}

// Request is the canonical anonymous-pipe lease to the isolated UID65532
// auth reader. Host directory pathname is deliberately not sent to the jail.
type Request struct {
	Session string         `json:"session"`
	Dev     uint64         `json:"directory_device"`
	Ino     uint64         `json:"directory_inode"`
	Name    string         `json:"database_name"`
	Reauth  bool           `json:"reauth"`
	Stopped bool           `json:"stopped_source"`
	Stamp   DirectoryStamp `json:"directory_stamp"`
	Files   [4]FileID      `json:"files"`
}

func (s Source) Request(session string, reauth bool) Request {
	return Request{Session: session, Dev: s.Directory.Dev, Ino: s.Directory.Ino, Name: s.Name, Reauth: reauth, Stopped: s.Stopped, Stamp: s.DirectoryStamp, Files: s.Files}
}
func (r Request) Source(dir string) Source {
	return Source{Dir: dir, Name: r.Name, Directory: FileID{r.Dev, r.Ino}, Files: r.Files, DirectoryStamp: r.Stamp, Stopped: r.Stopped}
}
