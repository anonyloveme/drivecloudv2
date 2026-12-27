//go:build linux

package hostclient

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// Template comes from a pinned, pristine same-engine rehearsal. It is NEVER
// captured from the container being authorized. Rendering runs offline and
// allows typed values only at JSON string boundaries. The daemon's entire
// normalized Config/HostConfig/argv/mount representation is then compared.
func RenderCandidateSpec(plan CandidatePlan, golden []byte, goldenSHA string) (CandidatePlan, error) {
	invalid := CandidatePlan{}
	if !hexID.MatchString(goldenSHA) || len(golden) == 0 || len(golden) > 512<<10 || sha(golden) != goldenSHA || !workerUnambiguous(golden) {
		return invalid, ErrRuntime
	}
	plan.SpecSHA = strings.Repeat("0", 64)
	if !plan.valid() {
		return invalid, ErrRuntime
	}
	var tree any
	dec := json.NewDecoder(bytes.NewReader(golden))
	dec.UseNumber()
	if dec.Decode(&tree) != nil {
		return invalid, ErrRuntime
	}
	tokens := strings.NewReplacer("@JOB@", plan.Job, "@NAME@", plan.name(), "@IMAGE@", plan.Image, "@ARTIFACT_SHA@", plan.ArtifactSHA, "@ARTIFACT_FILE@", plan.root()+"/artifact/telecloud", "@DATA@", plan.data(), "@CONTROL@", plan.Control, "@PORT@", strconv.Itoa(int(plan.LoopbackPort)), "@DENY_CIDRS@", plan.DenyCIDRs, "@DENY_HOSTS@", plan.DenyHosts, "@PUBLIC_ORIGIN@", plan.PublicOrigin, "@BACKUP_POLICY@", plan.root()+"/backup-policy", "@BACKUP_STAGE@", plan.root()+"/backup-stage")
	bad := false
	var render func(any) any
	render = func(v any) any {
		switch x := v.(type) {
		case string:
			s := tokens.Replace(x)
			if strings.Contains(s, "@") {
				bad = true
			}
			return s
		case []any:
			for i := range x {
				x[i] = render(x[i])
			}
		case map[string]any:
			for k, y := range x {
				if strings.Contains(k, "@") {
					bad = true
				}
				x[k] = render(y)
			}
		}
		return v
	}
	b, e := json.Marshal(render(tree))
	if bad || e != nil {
		return invalid, ErrRuntime
	}
	var c dcInspect
	if json.Unmarshal(b, &c) != nil {
		return invalid, ErrRuntime
	}
	h, e := c.digest()
	if e != nil {
		return invalid, ErrRuntime
	}
	plan.SpecSHA = h
	c.ID = strings.Repeat("e", 64)
	if !(CandidatePin{plan, c.ID}).matches(c) {
		return invalid, ErrRuntime
	}
	return plan, nil
}
