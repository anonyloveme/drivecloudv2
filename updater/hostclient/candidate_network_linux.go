//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type observedNetworks struct {
	Networks map[string]struct{ NetworkID, EndpointID, Gateway, IPAddress, GlobalIPv6Address, IPv6Gateway string }
	Ports    map[string]json.RawMessage
}

func (p CandidatePin) effectiveNetwork(s observedNetworks, started bool) bool {
	name := "none"
	if p.Plan.Private {
		name = "drivecloud-v2-app"
	}
	n, ok := s.Networks[name]
	if !ok || len(s.Networks) != 1 || n.NetworkID != "" && n.NetworkID != p.Plan.NetworkID || started && n.NetworkID != p.Plan.NetworkID {
		return false
	}
	bound := false
	for key, val := range s.Ports {
		if string(val) == "null" {
			continue
		}
		bound = true
		if !p.Plan.Private || key != "8091/tcp" {
			return false
		}
		var bindings []struct{ HostIP, HostPort string }
		if json.Unmarshal(val, &bindings) != nil || len(bindings) != 1 || bindings[0].HostIP != "127.0.0.1" || bindings[0].HostPort != strconv.Itoa(int(p.Plan.LoopbackPort)) {
			return false
		}
	}
	if !p.Plan.Private {
		return n.Gateway == "" && n.IPAddress == "" && n.IPv6Gateway == "" && n.GlobalIPv6Address == ""
	}
	if !started {
		return true
	}
	return bound && net.ParseIP(n.IPAddress) != nil && hexID.MatchString(n.EndpointID)
}
func (d *Docker) candidateNetwork(ctx context.Context, p CandidatePin, state dcState) error {
	if !p.Plan.valid() || !hexID.MatchString(p.CID) {
		return ErrRuntime
	}
	b, e := d.req(ctx, "GET", "/v1.41/containers/"+p.CID+"/json", 200, 4<<20, nil)
	var c struct {
		ID              string
		State           dcState
		NetworkSettings observedNetworks
	}
	if e != nil || json.Unmarshal(b, &c) != nil || c.ID != p.CID || state != c.State || !p.effectiveNetwork(c.NetworkSettings, state.Running) {
		return ErrRuntime
	}
	b, e = d.req(ctx, "GET", "/v1.41/networks/"+p.Plan.NetworkID, 200, 2<<20, nil)
	var netw struct {
		ID, Name, Driver, Scope string
		Ingress, ConfigOnly     bool
	}
	name, driver := "none", "null"
	if p.Plan.Private {
		name, driver = "drivecloud-v2-app", "bridge"
	}
	if e != nil || json.Unmarshal(b, &netw) != nil || netw.ID != p.Plan.NetworkID || netw.Name != name || netw.Driver != driver || netw.Scope != "local" || netw.ConfigOnly || netw.Ingress {
		return ErrRuntime
	}
	if state.Running && !p.Plan.Private {
		if state.Pid < 2 {
			return ErrRuntime
		}
		s, e := os.ReadFile(filepath.Join(d.proc, strconv.Itoa(state.Pid), "net", "dev"))
		if e != nil || len(s) > 65536 {
			return ErrRuntime
		}
		seen := false
		for _, l := range strings.Split(string(s), "\n") {
			i := strings.IndexByte(l, ':')
			if i < 0 {
				continue
			}
			if strings.TrimSpace(l[:i]) != "lo" || seen {
				return ErrRuntime
			}
			seen = true
		}
		if !seen {
			return ErrRuntime
		}
	}
	return nil
}
