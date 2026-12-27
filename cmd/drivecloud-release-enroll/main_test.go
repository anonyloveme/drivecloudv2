package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fake struct {
	existing, bypass, wrongActor, badBranch, selfReview, missingPublish, mutable bool
	setCalls                                                                     int
	sawSeed                                                                      []byte
	failSet                                                                      bool
}

func (f *fake) get(a ...string) ([]byte, error) {
	v := strings.Join(a, " ")
	switch {
	case strings.HasSuffix(v, "GET user"):
		if f.wrongActor {
			return []byte("{\"login\":\"other\"}"), nil
		}
		return []byte("{\"login\":\"anonyloveme\",\"id\":183944220}"), nil
	case strings.HasSuffix(v, "branches/drivecloud-release-control"):
		return []byte("{\"name\":\"drivecloud-release-control\",\"protected\":true}"), nil
	case strings.HasSuffix(v, "/deployment-branch-policies"):
		if f.badBranch {
			return []byte("{\"total_count\":1,\"branch_policies\":[{\"name\":\"*\",\"type\":\"branch\"}]}"), nil
		}
		return []byte("{\"total_count\":1,\"branch_policies\":[{\"name\":\"drivecloud-release-control\",\"type\":\"branch\"}]}"), nil
	case strings.HasSuffix(v, "/immutable-releases"):
		if f.mutable {
			return []byte("{\"enabled\":false}"), nil
		}
		return []byte("{\"enabled\":true}"), nil
	case strings.HasSuffix(v, "environments/drivecloud-stable-signing"), strings.HasSuffix(v, "environments/drivecloud-stable-publish"):
		name := "drivecloud-stable-signing"
		if strings.HasSuffix(v, "-publish") {
			name = "drivecloud-stable-publish"
			if f.missingPublish {
				return nil, errors.New("missing publish env")
			}
		}
		bypass := "false"
		if f.bypass {
			bypass = "true"
		}
		self := "true"
		if f.selfReview {
			self = "false"
		}
		return []byte("{\"name\":\"" + name + "\",\"id\":42,\"can_admins_bypass\":" + bypass + ",\"protection_rules\":[{\"type\":\"required_reviewers\",\"prevent_self_review\":" + self + ",\"reviewers\":[{\"type\":\"User\",\"reviewer\":{\"login\":\"anonyloveme\",\"id\":183944220}}]}],\"deployment_branch_policy\":{\"protected_branches\":false,\"custom_branch_policies\":true}}"), nil
	case strings.HasPrefix(v, "secret list"):
		if f.existing {
			return []byte("[{\"name\":\"" + seedName + "\"}]"), nil
		}
		return []byte("[]"), nil
	case strings.HasPrefix(v, "variable list"):
		return []byte("[]"), nil
	}
	return nil, errors.New("unexpected")
}
func (f *fake) set(seed []byte, args ...string) error {
	f.setCalls++
	f.sawSeed = append([]byte{}, seed...)
	if strings.Join(args, " ") != "secret set "+seedName+" --repo "+repo+" --env "+envName+" --app actions" {
		return errors.New("wrong scope")
	}
	if f.failSet {
		return errors.New("uncertain")
	}
	return nil
}
func TestOnlyPublicReceiptAndPrivatePipe(t *testing.T) {
	d := t.TempDir()
	out := filepath.Join(d, "public.json")
	seed := bytes.Repeat([]byte{7}, 32)
	f := &fake{}
	defer func() { clear(seed); clear(f.sawSeed) }()
	if e := enroll(f, out, bytes.NewReader(seed)); e != nil {
		t.Fatal(e)
	}
	if f.setCalls != 1 || string(f.sawSeed) != base64.StdEncoding.EncodeToString(seed) {
		t.Fatal("wrong pipe")
	}
	b, e := os.ReadFile(out)
	if e != nil || bytes.Contains(b, f.sawSeed) {
		t.Fatal("seed was persisted")
	}
	var p publicProof
	if json.Unmarshal(b, &p) != nil || p.Repository != "anonyloveme/drivecloudv2" || p.Channel != "stable" || len(p.Fingerprint) != 64 {
		t.Fatal("public receipt")
	}
	if e = enroll(f, out, bytes.NewReader(seed)); e == nil || f.setCalls != 1 {
		t.Fatal("overwrite")
	}
}
func TestRefusePreflightOrUncertain(t *testing.T) {
	for _, f := range []*fake{{existing: true}, {bypass: true}, {wrongActor: true}, {badBranch: true}, {selfReview: true}, {missingPublish: true}, {mutable: true}} {
		out := filepath.Join(t.TempDir(), "public.json")
		if enroll(f, out, bytes.NewReader(make([]byte, 32))) == nil || f.setCalls != 0 {
			t.Fatal("unexpected enrollment")
		}
		if _, e := os.Stat(out); !os.IsNotExist(e) {
			t.Fatal("created output on denied preflight")
		}
	}
	out := filepath.Join(t.TempDir(), "public.json")
	f := &fake{failSet: true}
	if enroll(f, out, bytes.NewReader(bytes.Repeat([]byte{1}, 32))) == nil || f.setCalls != 1 {
		t.Fatal("uncertain not refused")
	}
	if enroll(f, out, bytes.NewReader(bytes.Repeat([]byte{2}, 32))) == nil || f.setCalls != 1 {
		t.Fatal("uncertain replaced")
	}
	clear(f.sawSeed)
}
