package hosttransition

// Stage B gate FOUNDATION. Existing cmd/startup/factory/admission code is
// deliberately NOT wired to this half implementation. Every gate returns HOLD
// until neutral protected forward-anchor verification, actual runtime proof
// and C/D integration are independently complete. No default authority token.
import "errors"

var ErrIntegrationHold=errors.New("direct host recovery gate not integrated")

type GatePoint string
const(
	GateDaemon GatePoint="daemon-entry"
	GateRunBeforeOpen GatePoint="startup-run-before-open"
	GateFactory GatePoint="lifecycle-factory-before-dependencies"
	GateAdmissionHandle GatePoint="admission-handle"
	GateCheckLedger GatePoint="admission-check-before-ledger"
	GateIssueApproval GatePoint="admission-before-issue"
	GateEngineStart GatePoint="admission-before-engine-start"
	GateResolve GatePoint="admission-resolve"
	GateStillEligible GatePoint="admission-still-eligible"
	GateFetchSelected GatePoint="admission-fetch-selected"
	GateProofHelper GatePoint="prove-transaction-mounts-before-open"
	GateMountHelper GatePoint="mount-transaction-backup-before-open"
	GateProjectionBinding GatePoint="projection-binding"
	GateBackupSelection GatePoint="backup-selection"
)
// Exact dispatch classification only. Does not authorize even valid argv.
// The six legacy/bootstrap/enrollment commands explicitly refuse in the
// recovery-specific future binary; other unknown/extra arguments also refuse.
func ClassifyDirectInvocation(args []string)(GatePoint,error){
	if len(args)==0{return GateDaemon,nil}
	if len(args)!=1{return "",errRefused}
	switch args[0]{
	case "prove-transaction-mounts":return GateProofHelper,nil
	case "mount-transaction-backup":return GateMountHelper,nil
	case "forward-materialize-profile","bootstrap-forward","admit-bootstrap-forward",
		"forward-enroll-serve","admit-bootstrap-a","bootstrap-a":return "",errRefused
	default:return "",errRefused
	}
}
// No authority type or constructor is exported; even this zero-value
// guard can only refuse. Later coherent diff must implement exact real
// proof before each entry's side effects; never simply delete this HOLD.
type directGate struct{}
func (directGate) require(point GatePoint)error{
	switch point{
	case GateDaemon,GateRunBeforeOpen,GateFactory,GateAdmissionHandle,GateCheckLedger,
		GateIssueApproval,GateEngineStart,GateResolve,GateStillEligible,
		GateFetchSelected,GateProofHelper,GateMountHelper,GateProjectionBinding,GateBackupSelection:
		return ErrIntegrationHold
	default:return errRefused
	}
}
