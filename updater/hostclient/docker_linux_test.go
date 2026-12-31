//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type echo func(*http.Request) (*http.Response, error)

func (e echo) RoundTrip(r *http.Request) (*http.Response, error) { return e(r) }

type runtimeFixture struct {
	mu          sync.Mutex
	t           *testing.T
	p           OptionsPin
	c           dcInspect
	d           *Docker
	activeOther bool
	term        int
	sv          *httptest.Server
}

func fixture(t *testing.T) *runtimeFixture {
	t.Helper()
	f := &runtimeFixture{t: t}
	f.p = OptionsPin{CID: strings.Repeat("c", 64), Name: "/drivecloud-v2-synthetictest", Image: "sha256:" + strings.Repeat("a", 64), Data: "/fixtures/fake-data", Bytes: 113, Restart: 0}
	elf := strings.Repeat("z", 113)
	f.p.ArtifactSHA = sha([]byte(elf))
	p := t.TempDir()
	dir := filepath.Join(p, "276")
	if os.Mkdir(dir, 0700) != nil {
		t.Fatal()
	}
	for n, v := range map[string]string{"exe": elf, "cgroup": "0::/system.slice/docker-" + f.p.CID + ".scope\n", "stat": "276 (test app) S " + strings.Repeat("0 ", 18) + "5623 0 0"} {
		if os.WriteFile(filepath.Join(dir, n), []byte(v), 0444) != nil {
			t.Fatal()
		}
	}
	f.c = dcInspect{ID: f.p.CID, Name: f.p.Name, Image: f.p.Image, Path: "/app/telecloud", State: dcState{Status: "running", Running: true, Pid: 276, StartedAt: "2026-01-01T00:00:00Z"}, Config: json.RawMessage(`{"User":"65532:65532","WorkingDir":"/app"}`), HostConfig: json.RawMessage(`{"OomKillDisable":false,"ReadonlyRootfs":true,"NetworkMode":"drivecloud-v2-app","CapDrop":["ALL"],"SecurityOpt":["no-new-privileges:true"],"RestartPolicy":{"Name":"no"}}`), Mounts: []dcMount{{"bind", f.p.Data, "/app/data", "rprivate", true}}}
	f.p.SpecSHA, _ = f.c.digest()
	f.sv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1.41/containers/"+f.p.CID+"/json":
			json.NewEncoder(w).Encode(f.c)
		case r.Method == "GET" && r.URL.Path == "/v1.41/containers/json" && r.URL.RawQuery == "all=1":
			data := []map[string]any{{"Id": f.p.CID, "State": f.c.State.Status, "Mounts": f.c.Mounts}}
			if f.activeOther {
				data = append(data, map[string]any{"Id": strings.Repeat("a", 64), "State": "running", "Mounts": []dcMount{{"bind", "/fixtures", "/data", "rprivate", true}}})
			}
			json.NewEncoder(w).Encode(data)
		case r.Method == "POST" && r.URL.Path == "/v1.41/containers/"+f.p.CID+"/kill" && r.URL.RawQuery == "signal=SIGTERM":
			f.term++
			f.c.State = dcState{Status: "exited", Pid: 0, ExitCode: 0, StartedAt: "2026-01-01T00:00:00Z", FinishedAt: "2026-01-01T00:01:00Z"}
			w.WriteHeader(204)
		default:
			t.Errorf("unpermitted Docker operation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	f.d = &Docker{client: &http.Client{Transport: echo(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme = "http"
		r.URL.Host = strings.TrimPrefix(f.sv.URL, "http://")
		return http.DefaultTransport.RoundTrip(r)
	})}, proc: p}
	t.Cleanup(f.sv.Close)
	return f
}
func TestVerifiedStopOnlyTerm(t *testing.T) {
	f := fixture(t)
	ctx, c := context.WithTimeout(context.Background(), 2*time.Second)
	defer c()
	v, e := f.d.Observe(ctx, f.p)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(v.Process, "5623") {
		t.Fatal(v.Process)
	}
	if f.d.Stop(ctx, f.p, v, func() bool { return true }) != nil || f.d.Seal(ctx, f.p) != nil || f.term != 1 {
		t.Fatal("graceful stop not proven")
	}
	if f.d.Stop(ctx, f.p, v, func() bool { return true }) == nil || f.term != 1 {
		t.Fatal("duplicate stop")
	}
}
func TestPinAndSealFailures(t *testing.T) {
	for _, i := range []string{"unfenced", "other_mount", "moved_process", "wrong_image", "bad_namespace", "privilege", "restarted", "wrong_binary", "wrong_source", "wrong_container", "mount_order", "dead", "paused"} {
		t.Run(i, func(t *testing.T) {
			f := fixture(t)
			ctx := context.Background()
			v, e := f.d.Observe(ctx, f.p)
			if e != nil {
				t.Fatal(e)
			}
			switch i {
			case "other_mount":
				f.activeOther = true
			case "moved_process":
				v.Process = "different"
			case "wrong_image":
				f.c.Image = "sha256:" + strings.Repeat("9", 64)
			case "bad_namespace":
				file := filepath.Join(f.d.proc, "276", "cgroup")
				if e := os.Chmod(file, 0600); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(file, []byte("0::/another-scope\n"), 0600); e != nil {
					t.Fatal(e)
				}
			case "privilege":
				f.c.HostConfig = json.RawMessage(`{"Privileged":true}`)
			case "restarted":
				f.c.RestartCount++
			case "wrong_binary":
				f.p.ArtifactSHA = strings.Repeat("1", 64)
			case "wrong_source":
				f.c.Mounts[0].Source = "/elsewhere"
			case "wrong_container":
				f.c.ID = strings.Repeat("b", 64)
			case "mount_order":
				f.c.Mounts = append(f.c.Mounts, dcMount{"bind", "/device", "/out", "", false})
			case "dead":
				f.c.State.Dead = true
			case "paused":
				f.c.State.Paused = true
			}
			if f.d.Stop(ctx, f.p, v, func() bool { return i != "unfenced" }) == nil || f.term != 0 {
				t.Fatal(fmt.Sprintf("unsafe stop for %s", i))
			}
		})
	}
}
func TestPostExitSealRefusesAliasedOrUnclean(t *testing.T) {
	f := fixture(t)
	f.c.State = dcState{Status: "exited", FinishedAt: "2026-01-01T00:01:00Z", ExitCode: 137}
	if f.d.Seal(context.Background(), f.p) == nil {
		t.Fatal("accepted forced exit")
	}
	f.c.State.ExitCode = 0
	f.activeOther = true
	if f.d.Seal(context.Background(), f.p) == nil {
		t.Fatal("another worker mount")
	}
}
