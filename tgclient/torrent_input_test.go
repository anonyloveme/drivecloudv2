package tgclient

import "testing"

const (
	hexHash   = "c12fe1c06bba254a9dc9f519b335aa7c1367a88a" // 40 hex chars
	b32Hash   = "YEX6DQDLXISUVHOJ6UM3GNNKPQJWPKEK"         // 32 base32 chars
	shortHash = "KHONG-PHAI-HASH"
)

func TestIsValidTorrentInput_AcceptsRealMagnet(t *testing.T) {
	cases := []string{
		"magnet:?xt=urn:btih:" + hexHash,
		"magnet:?xt=urn:btih:" + hexHash + "&dn=Big+Buck+Bunny&tr=udp%3A%2F%2Ftracker.example%3A80",
		"magnet:?dn=Name&xt=urn:btih:" + hexHash,
		"magnet:?xt=urn:btih:" + b32Hash,
		"MAGNET:?XT=URN:BTIH:" + hexHash, // scheme/param casing varies in the wild
	}
	for _, in := range cases {
		if !IsValidTorrentInput(in) {
			t.Errorf("expected valid magnet, got invalid: %q", in)
		}
	}
}

// Regression: any string starting with "magnet:" used to pass validation, so the
// handler returned 200 "started" and the background task failed silently.
func TestIsValidTorrentInput_RejectsGarbageMagnet(t *testing.T) {
	cases := []string{
		"magnet:?xt=urn:btih:" + shortHash,
		"magnet:?xt=urn:btih:",
		"magnet:?xt=urn:btih:123",
		"magnet:",
		"magnet:?dn=only-a-name",
		"magnet:?xt=urn:btih:zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", // 40 chars but not hex
		"magnet:?xt=urn:btih:" + hexHash[:39],                          // 39 hex chars
	}
	for _, in := range cases {
		if IsValidTorrentInput(in) {
			t.Errorf("expected invalid magnet, got valid: %q", in)
		}
	}
}

func TestIsValidTorrentInput_HttpTorrentFiles(t *testing.T) {
	valid := []string{
		"https://example.com/file.torrent",
		"http://example.com/dir/a.torrent",
		"https://example.com/file.TORRENT",
		"https://example.com/file.torrent?token=abc",
	}
	for _, in := range valid {
		if !IsValidTorrentInput(in) {
			t.Errorf("expected valid torrent url: %q", in)
		}
	}
	invalid := []string{
		"https://example.com/file.zip",
		"https://example.com/",
		"ftp://example.com/file.torrent",
		"khong-phai-url",
		"",
	}
	for _, in := range invalid {
		if IsValidTorrentInput(in) {
			t.Errorf("expected invalid input: %q", in)
		}
	}
}

// Output shapes captured from real aria2c 1.37.0 runs (see torrent.go).
func TestCleanTorrentName(t *testing.T) {
	cases := []struct{ in, want string }{
		// Magnet metadata phase: real name, '+' stands for a space
		{"[MEMORY][METADATA]Big+Buck+Bunny", "Big Buck Bunny"},
		{"[MEMORY][METADATA]", ""},
		// Torrent phase: path + "(Nmore)" summary suffix
		{".run/tmpt/Big Buck Bunny/Big Buck Bunny.en.srt (2more)", "Big Buck Bunny"},
		{`D:\tmp\torrent_x\Show\ep1.mkv (12 more)`, "Show"},
		// Plain names survive untouched
		{"ubuntu-24.04.iso", "ubuntu-24.04.iso"},
		// Extension and tags
		{"[METADATA]debian.torrent", "debian"},
		// Garbage handlers
		{"#1.4GiB", ""},
		{"   ", ""},
	}
	for _, c := range cases {
		got := cleanTorrentName(c.in)
		if got != c.want {
			t.Errorf("cleanTorrentName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPreferTorrentName(t *testing.T) {
	if !preferTorrentName("Big Buck Bunny", "Torrent") {
		t.Error("first real name should win over the default")
	}
	if preferTorrentName("a/b", "Some Name") {
		t.Error("a name that still looks like a path must never be preferred")
	}
	if !preferTorrentName("Ubuntu 24.04 Desktop", "ubuntu") {
		t.Error("longer candidate should win")
	}
	if preferTorrentName("ubuntu", "Ubuntu 24.04 Desktop") {
		t.Error("shorter candidate should not win")
	}
	if preferTorrentName("", "Keep") {
		t.Error("empty candidate must be ignored")
	}
}
