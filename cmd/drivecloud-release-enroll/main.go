// Portable FIRST enrollment helper. Runs on the owner's verified terminal,
// never on CI/VPS. Only a public receipt is persisted. The seed goes directly
// to GitHub CLI's encrypted environment secret input, not a file, argv or log.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const repo = "github.com/anonyloveme/drivecloudv2"
const envName = "drivecloud-stable-signing"
const seedName = "DRIVECLOUD_RELEASE_ED25519_SEED_B64"

var refused = errors.New("enrollment refused")

type publicProof struct {
	Repository  string `json:"repository"`
	Channel     string `json:"channel"`
	Environment string `json:"environment"`
	PublicB64   string `json:"public_key"`
	Fingerprint string `json:"sha256"`
}
type cli interface {
	get(...string) ([]byte, error)
	set([]byte, ...string) error
}
type ghCLI struct {
	ctx  context.Context
	path string
}

func (g ghCLI) command(args []string) *exec.Cmd {
	c := exec.CommandContext(g.ctx, g.path, args...)
	// Never ask another program to print credentials, and disable debugging and
	// host-selection overrides. The operator uses an existing authorized login.
	c.Env = []string{}
	for _, v := range os.Environ() {
		k := strings.ToUpper(strings.SplitN(v, "=", 2)[0])
		if k != "GH_HOST" && k != "GH_DEBUG" && k != "GH_PROMPT_DISABLED" && k != "GH_TELEMETRY" && k != "DEBUG" {
			c.Env = append(c.Env, v)
		}
	}
	c.Env = append(c.Env, "GH_HOST=github.com", "GH_PROMPT_DISABLED=1", "GH_TELEMETRY=disabled")
	c.Stderr = io.Discard
	return c
}
func (g ghCLI) get(args ...string) ([]byte, error) {
	c := g.command(args)
	b, e := c.Output()
	if e != nil || len(b) > 1<<20 {
		return nil, refused
	}
	return b, nil
}
func (g ghCLI) set(seed []byte, args ...string) error {
	c := g.command(args)
	c.Stdin = bytes.NewReader(seed)
	c.Stdout = io.Discard
	if c.Run() != nil {
		return refused
	}
	return nil
}
func jsonGet(g cli, v any, args ...string) error {
	b, e := g.get(args...)
	if e != nil || json.Unmarshal(b, v) != nil {
		return refused
	}
	return nil
}
func environmentPreflight(g cli, name string) error {
	var environment struct {
		Name            string `json:"name"`
		ID              uint64 `json:"id"`
		CanAdminsBypass *bool  `json:"can_admins_bypass"`
		Protection      []struct {
			Type              string `json:"type"`
			PreventSelfReview *bool  `json:"prevent_self_review"`
			Reviewers         []struct {
				Type     string `json:"type"`
				Reviewer struct {
					Login string `json:"login"`
					ID    uint64 `json:"id"`
				} `json:"reviewer"`
			} `json:"reviewers"`
		} `json:"protection_rules"`
		Policy struct {
			Protected bool `json:"protected_branches"`
			Custom    bool `json:"custom_branch_policies"`
		} `json:"deployment_branch_policy"`
	}
	if jsonGet(g, &environment, "api", "--hostname", "github.com", "--method", "GET", "repos/anonyloveme/drivecloudv2/environments/"+name) != nil || environment.Name != name || environment.ID == 0 || environment.CanAdminsBypass == nil || *environment.CanAdminsBypass || environment.Policy.Protected || !environment.Policy.Custom {
		return refused
	}
	reviewers := 0
	rules := 0
	for _, p := range environment.Protection {
		if p.Type == "required_reviewers" {
			rules++
			if p.PreventSelfReview == nil || !*p.PreventSelfReview {
				return refused
			}
			for _, r := range p.Reviewers {
				if r.Type != "User" || r.Reviewer.Login != "anonyloveme" || r.Reviewer.ID != 183944220 {
					return refused
				}
				reviewers++
			}
		}
	}
	if reviewers != 1 || rules != 1 {
		return refused
	}
	var branches struct {
		Total    int `json:"total_count"`
		Policies []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"branch_policies"`
	}
	if jsonGet(g, &branches, "api", "--hostname", "github.com", "--method", "GET", "repos/anonyloveme/drivecloudv2/environments/"+name+"/deployment-branch-policies") != nil || branches.Total != 1 || len(branches.Policies) != 1 || branches.Policies[0].Name != "drivecloud-release-control" || branches.Policies[0].Type != "branch" {
		return refused
	}

	return nil
}
func preflight(g cli) error {
	var user struct {
		Login string `json:"login"`
		ID    uint64 `json:"id"`
	}
	if jsonGet(g, &user, "api", "--hostname", "github.com", "--method", "GET", "user") != nil || user.Login != "anonyloveme" || user.ID != 183944220 {
		return refused
	}
	var branch struct {
		Name      string `json:"name"`
		Protected bool   `json:"protected"`
	}
	if jsonGet(g, &branch, "api", "--hostname", "github.com", "--method", "GET", "repos/anonyloveme/drivecloudv2/branches/drivecloud-release-control") != nil || branch.Name != "drivecloud-release-control" || !branch.Protected {
		return refused
	}
	if environmentPreflight(g, envName) != nil || environmentPreflight(g, "drivecloud-stable-publish") != nil {
		return refused
	}
	var immutable struct {
		Enabled bool `json:"enabled"`
	}
	// The owner credential used here may read the repository Administration
	// setting; the restricted publishing job cannot and must not get this token.
	if jsonGet(g, &immutable, "api", "--hostname", "github.com", "--method", "GET", "repos/anonyloveme/drivecloudv2/immutable-releases") != nil || !immutable.Enabled {
		return refused
	}
	// Secret list contains names only, never list or access any secret values.
	for _, scope := range [][]string{{"--env", envName}, {"--env", "drivecloud-stable-publish"}, {"--app", "actions"}} {
		args := append([]string{"secret", "list", "--repo", repo, "--json", "name"}, scope...)
		var rows []struct {
			Name string `json:"name"`
		}
		if jsonGet(g, &rows, args...) != nil || rows == nil {
			return refused
		}
		for _, r := range rows {
			if strings.EqualFold(r.Name, seedName) {
				return refused
			}
		}
	}
	// Public pin variables must also be unconfigured for new enrollment. No
	// silent replacement of an existing key, even if the secret was deleted.
	var vars []struct {
		Name string `json:"name"`
	}
	if jsonGet(g, &vars, "variable", "list", "--repo", repo, "--json", "name") != nil || vars == nil {
		return refused
	}
	for _, v := range vars {
		if v.Name == "DRIVECLOUD_RELEASE_PUBLIC_B64" || v.Name == "DRIVECLOUD_RELEASE_FINGERPRINT" {
			return refused
		}
	}
	return nil
}
func enroll(g cli, out string, random io.Reader) error {
	if preflight(g) != nil {
		return refused
	}
	// Separate operator review must already have confirmed no signed release,
	// no pinned runtime trust, and no existing key on any computer/escrow.
	if _, e := os.Lstat(out); !os.IsNotExist(e) {
		return refused
	}
	// Public durable receipt is created before import; any uncertainty STOP.
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, e := io.ReadFull(random, seed); e != nil {
		return refused
	}
	key := ed25519.NewKeyFromSeed(seed)
	defer clear(key)
	pub := key.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	raw, e := json.Marshal(publicProof{"anonyloveme/drivecloudv2", "stable", envName, base64.StdEncoding.EncodeToString(pub), hex.EncodeToString(sum[:])})
	if e != nil {
		return refused
	}
	f, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return refused
	}
	n, e := f.Write(raw)
	sync := f.Sync()
	ce := f.Close()
	if e != nil || n != len(raw) || sync != nil || ce != nil {
		return refused
	}
	// A fresh check after recording public identity; check cannot prevent an
	// administrator racing the operation. Owner must be sole configurator.
	if preflight(g) != nil {
		return refused
	}
	encoded := make([]byte, base64.StdEncoding.EncodedLen(len(seed)))
	defer clear(encoded)
	base64.StdEncoding.Encode(encoded, seed)
	if g.set(encoded, "secret", "set", seedName, "--repo", repo, "--env", envName, "--app", "actions") != nil {
		return refused
	}
	return nil
}
func main() {
	if len(os.Args) != 4 || os.Args[1] != "approve-first-drivecloud-stable-key" || !filepath.IsAbs(os.Args[2]) || !filepath.IsAbs(os.Args[3]) || os.Getenv("GITHUB_ACTIONS") != "" {
		fmt.Fprintln(os.Stderr, "Refused. Use only the approved owner terminal enrollment procedure.")
		os.Exit(1)
	}
	// Explicitly pinned operator-provided official GitHub CLI binary path.
	st, e := os.Lstat(os.Args[2])
	if e != nil || !st.Mode().IsRegular() {
		fmt.Fprintln(os.Stderr, "Refused GitHub CLI path.")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if enroll(ghCLI{ctx, os.Args[2]}, os.Args[3], rand.Reader) != nil {
		fmt.Fprintln(os.Stderr, "Enrollment refused/uncertain. STOP; inspect public receipt and the secret name only. Never retry or overwrite blindly.")
		os.Exit(1)
	}
	fmt.Println("First DriveCloud environment key uploaded. Only the public receipt is saved. Independently verify its fingerprint before configuring trust.")
}
