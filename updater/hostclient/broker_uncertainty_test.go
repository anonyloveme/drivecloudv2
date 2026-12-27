package hostclient

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWorkerAckAmbiguity(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, k := range []string{"missing-ack", "other-owner", "other-id", "duplicate-key", "alias-case", "nested-dup", "over-depth"} {
		t.Run(k, func(t *testing.T) {
			f := brokerFixture("fetch_complete", "torrent", true)
			switch k {
			case "missing-ack":
				delete(f, id+"/ack.json")
			case "other-owner":
				f[id+"/ack.json"].Data = []byte(`{"job_id":"` + id + `","owner_scope":"other"}`)
			case "other-id":
				f[id+"/ack.json"].Data = []byte(`{"job_id":"` + strings.Repeat("b", 32) + `","owner_scope":"admin"}`)
			case "duplicate-key", "alias-case":
				key := "state"
				if k == "alias-case" {
					key = "State"
				}
				v := f["receipts/"+id+".json"]
				v.Data = []byte(strings.Replace(string(v.Data), `"state":"fetch_complete"`, `"`+key+`":"running","state":"fetch_complete"`, 1))
			case "nested-dup":
				f[id+"/result.json"] = &fstest.MapFile{Data: []byte(`{"status":"complete","x":{"k":1,"k":2}}`)}
			case "over-depth":
				f[id+"/result.json"].Data = []byte(`{"status":"complete","x":` + strings.Repeat("[", 48) + "0" + strings.Repeat("]", 48) + "}")
			}
			if ProveWorkerLedgerIdle(context.Background(), f) == nil {
				t.Fatal("ambiguous receipt accepted")
			}
		})
	}
}
