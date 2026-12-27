package gateway

type ControlRequest struct {
	Protocol                               int
	Command, Boot, Transaction, ReleaseSHA string
	Epoch                                  uint64
}
type ControlResponse struct {
	Protocol int
	OK       bool
	Boot     string
	Status   Status
	Error    string
}
type AdmissionGrant struct {
	Protocol                                                          int
	Boot, Transaction, ReleaseSHA, Upstream, LoginSHA, AttestationSHA string
	Epoch                                                             uint64
	Issued, Expires                                                   int64
}
