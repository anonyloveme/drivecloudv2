package hosttransition

import "testing"

func TestDirectInvocationClassificationNeverGrantsAuthority(t *testing.T){
	for _,q:=range []struct{args []string;want GatePoint}{
		{nil,GateDaemon},{[]string{"prove-transaction-mounts"},GateProofHelper},{[]string{"mount-transaction-backup"},GateMountHelper},
	}{
		point,e:=ClassifyDirectInvocation(q.args);if e!=nil||point!=q.want{t.Fatal("classification mismatch")}
		if (directGate{}).require(point)!=ErrIntegrationHold{t.Fatal("unintegrated entry authorized")}
	}
	for _,args:=range [][]string{
		{"forward-materialize-profile","x","y"},{"bootstrap-forward","x","y"},{"admit-bootstrap-forward","x","y"},
		{"forward-enroll-serve"},{"admit-bootstrap-a","x","y"},{"bootstrap-a","x","y"},
		{"forward-materialize-profile"},{"bootstrap-forward"},{"admit-bootstrap-forward"},{"admit-bootstrap-a"},{"bootstrap-a"},
		{"prove-transaction-mounts","extra"},{"mount-transaction-backup","extra"},{"unknown"},{"--version"},
	}{if _,e:=ClassifyDirectInvocation(args);e==nil{t.Fatalf("unsupported invocation accepted: %v",args)}}
}
func TestEveryFutureGatePointFailsClosed(t *testing.T){
	for _,p:=range []GatePoint{GateDaemon,GateRunBeforeOpen,GateFactory,GateAdmissionHandle,GateCheckLedger,
		GateIssueApproval,GateEngineStart,GateResolve,GateStillEligible,GateFetchSelected,
		GateProofHelper,GateMountHelper,GateProjectionBinding,GateBackupSelection}{
		if (directGate{}).require(p)!=ErrIntegrationHold{t.Fatalf("unexpected authorization for %s",p)}
	}
	if (directGate{}).require("")==nil||(directGate{}).require("unrecognized")==nil{t.Fatal("unknown path accepted")}
}
