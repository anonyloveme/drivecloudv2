//go:build linux

package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	hc "telecloud/updater/hostclient"
	"telecloud/updater/startup"
	tx "telecloud/updater/transaction"
)

const etc = "/etc/drivecloud-updater"
const varRoot = "/var/lib/drivecloud-updater"

type Profile struct {
	Format                                                                                           int
	Origin                                                                                           string
	GatewayIngress, Upstream                                                                         string
	Image, OfflineNetwork, PrivateNetwork, OfflineTemplateSHA, PrivateTemplateSHA, BackupTemplateSHA string
	DenyCIDRs, DenyHosts                                                                             string
	ActorSHA, CredentialSHA, SchemaDigest                                                            string
	WorkerPaths                                                                                      hc.WorkerPaths
	WorkerPins                                                                                       hc.WorkerHookPins
	PublicLoginBeaconSHA                                                                             string `json:"PublicLoginBeaconSHA,omitempty"`
}

// Only normalized root-owned single-link files under fixed provisioned paths.
func blob(path string, max int64) ([]byte, error) {
	if filepath.Dir(path) != etc || len(filepath.Base(path)) < 2 {
		return nil, errProof
	}
	for d := etc; ; d = filepath.Dir(d) {
		s, e := os.Lstat(d)
		if e != nil || !s.IsDir() || s.Mode().Perm()&0022 != 0 || s.Sys().(*syscall.Stat_t).Uid != 0 {
			return nil, errProof
		}
		if d == "/" {
			break
		}
	}
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, errProof
	}
	f := os.NewFile(uintptr(fd), "protected")
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || (s.Mode().Perm() != 0400 && s.Mode().Perm() != 0444) || s.Size() < 2 || s.Size() > max {
		return nil, errProof
	}
	st := s.Sys().(*syscall.Stat_t)
	if st.Uid != 0 || st.Gid != 0 || st.Nlink != 1 {
		return nil, errProof
	}
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	a, ae := os.Lstat(path)
	if e != nil || ae != nil || int64(len(b)) != s.Size() || !os.SameFile(a, s) || a.Sys().(*syscall.Stat_t).Ctim != st.Ctim {
		return nil, errProof
	}
	return b, nil
}
func decoded(path string, p any) error {
	b, e := blob(path, 65536)
	if e != nil || !fixed(b, p) {
		return errProof
	}
	return nil
}
func localPort(s string) uint16 {
	h, p, e := net.SplitHostPort(s)
	n, e2 := strconv.Atoi(p)
	if e != nil || e2 != nil || h != "127.0.0.1" || n < 1024 || n > 65535 || p != strconv.Itoa(n) {
		return 0
	}
	return uint16(n)
}
func (p Profile) valid() bool {
	u, e := url.Parse(p.Origin)
	if p.Format != 1 || e != nil || u.Scheme != "https" || u.Host == "" || p.Origin != "https://"+u.Host || u.User != nil || len(p.Origin) > 512 || strings.ToLower(p.Origin) != p.Origin || localPort(p.GatewayIngress) == 0 || localPort(p.Upstream) == 0 || p.Upstream == p.GatewayIngress || !strings.HasPrefix(p.Image, "sha256:") || !hexN(strings.TrimPrefix(p.Image, "sha256:"), 64) || p.PrivateNetwork == p.OfflineNetwork || p.DenyCIDRs == "" || p.DenyHosts == "" || len(p.DenyCIDRs) > 2048 || len(p.DenyHosts) > 2048 {
		return false
	}
	for _, s := range []string{p.OfflineNetwork, p.PrivateNetwork, p.OfflineTemplateSHA, p.PrivateTemplateSHA, p.ActorSHA, p.CredentialSHA, p.SchemaDigest, p.WorkerPins.Broker, p.WorkerPins.Supervisor, p.WorkerPins.SocketUnit, p.WorkerPins.BrokerUnit, p.WorkerPins.SupervisorUnit, p.WorkerPins.Verifier} {
		if !hexN(s, 64) {
			return false
		}
	}
	return (p.BackupTemplateSHA == "" || hexN(p.BackupTemplateSHA, 64)) && (p.PublicLoginBeaconSHA == "" || hexN(p.PublicLoginBeaconSHA, 64))
}

// ValidForwardTemplate applies the same stock validation to operator preparation, before writing an authenticated profile.
func (p Profile) ValidForwardTemplate() bool { return p.valid() }
func loadProfile() (Profile, error) {
	var p Profile
	if os.Geteuid() != 0 || decoded(etc+"/host-profile.json", &p) != nil || !p.valid() {
		return Profile{}, errProof
	}
	return p, nil
}
func (p Profile) unchanged() bool { q, e := loadProfile(); return e == nil && q == p }

type GenesisRuntime struct {
	Format      int
	Identity    tx.Identity
	Runtime     hc.RuntimeBinding
	Admission   hc.PrivateAdmission
	BoundarySHA string
	Prior       hc.OptionsPin
	PriorVolume hc.RuntimeBinding
	Enrollment  *hc.ForwardEnrollmentMount `json:"Enrollment,omitempty"`
}

func genesis() (GenesisRuntime, error) {
	var g GenesisRuntime
	if _, e := os.Lstat(startup.ActiveForwardPlanFile()); os.IsNotExist(e) && !startup.UseForwardPlanV2() {
		if decoded(etc+"/bootstrap-a-runtime.json", &g) != nil || g.Format != 1 || g.Identity.Sequence != 1 || g.Identity.Version != "2.0.0" || g.Enrollment != nil {
			return GenesisRuntime{}, errProof
		}
	} else {
		if e != nil {
			return GenesisRuntime{}, errProof
		}
		b, e := blob(startup.ActiveForwardPlanFile(), 32768)
		if e != nil {
			return GenesisRuntime{}, errProof
		}
		sh := sha256.Sum256(b)
		q, e := startup.ReadForwardPlan(hex.EncodeToString(sh[:]))
		if e != nil || decoded(startup.ForwardRuntimeFile, &g) != nil || g.Format != 2 || g.Identity != q.Target ||
			g.PriorVolume.Identity != q.Prior || hash(g.Runtime) != q.TargetRuntimeSHA || g.Enrollment == nil || g.Enrollment.ArtifactSHA != q.Target.ArtifactSHA256 || g.Enrollment.Device == 0 || g.Enrollment.Inode == 0 {
			return GenesisRuntime{}, errProof
		}
	}
	if !genesisVersion(g.Identity) || g.Runtime.Identity != g.Identity || !g.Identity.Valid() || g.Admission.Target != g.Identity.ArtifactSHA256 || !hexN(g.Admission.LoginSHA, 64) || !hexN(g.Admission.AttestationSHA, 64) || !hexN(g.BoundarySHA, 64) || !g.Prior.Valid() || g.Runtime.Run.CID == g.Prior.CID || g.PriorVolume.Run != g.Prior {
		return GenesisRuntime{}, errProof
	}
	return g, nil
}

func installedGenesis(id tx.Identity) (GenesisRuntime, bool, error) {
	g, e := genesis()
	if e != nil {
		return GenesisRuntime{}, false, errProof
	}
	first, e := classifyGenesis(id, g.Identity)
	return g, first, e
}
func anchored(ctx context.Context, d *hc.Docker, id tx.Identity) (hc.RuntimeBinding, error) {
	var b hc.RuntimeBinding
	g, first, e := installedGenesis(id)
	if e != nil {
		return b, errProof
	}
	if first {
		b = g.Runtime
	} else {
		var e error
		b, e = hc.PriorRuntime(id)
		if e != nil {
			return b, errProof
		}
	}
	if b.Identity != id {
		return hc.RuntimeBinding{}, errProof
	}
	v, e := d.BindLiveDB(ctx, id, b.Run, b.Data, b.DB)
	if e != nil || v != b {
		return hc.RuntimeBinding{}, errProof
	}
	return b, nil
}
func (p Profile) gold(private, vault bool) ([]byte, string, error) {
	file, sha := "offline-template.json", p.OfflineTemplateSHA
	if private {
		file, sha = "private-template.json", p.PrivateTemplateSHA
	}
	if vault {
		file, sha = "backup-template.json", p.BackupTemplateSHA
		if x, _, enabled, e := firstBExtension(p); e != nil {
			return nil, "", e
		} else if enabled {
			sha = x.TemplateSHA
		}
	}
	b, e := blob(etc+"/"+file, 512<<10)
	if e != nil || !hexN(sha, 64) {
		return nil, "", errProof
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != sha {
		return nil, "", errProof
	}
	return bytes.Clone(b), sha, nil
}
func marker(a any) []byte { b, _ := json.Marshal(a); return b }
