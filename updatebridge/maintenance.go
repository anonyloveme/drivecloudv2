package updatebridge

import (
	"encoding/json"
	"net/http"
)

const MaintenancePath = "/.well-known/drivecloud-update-status"

// Mount directly on the *independent* same-origin maintenance listener. The
// caller reads only the root-owned durable journal, not an app/request field.
// This is deliberately public-safe: no version, owner, IDs, secrets or errors.
func MaintenanceStatus(read func() (phase string, active bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != MaintenancePath || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		if r.Method != "GET" {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		if read == nil {
			w.WriteHeader(503)
			return
		}
		p, active := read()
		if !active {
			w.WriteHeader(204)
			return
		}
		// Do not suggest that an app is serving or restored until authenticated
		// health returns. Terminal state is exposed only by the admin endpoint.
		label := ""
		switch p {
		case "accepted", "preparing", "maintenance_pending", "draining", "stop_pending":
			label = "preparing"
		case "snapshot_pending":
			label = "saving"
		case "trial_pending":
			label = "checking"
		case "activate_pending", "open_pending", "complete":
			label = "switching"
		case "blocked", "rollback_pending", "rolled_back", "manual_forward", "manual_recovery":
			label = "waiting"
		default:
			w.WriteHeader(503)
			return
		}
		_ = json.NewEncoder(w).Encode(struct {
			Maintenance bool   `json:"maintenance"`
			Phase       string `json:"phase"`
		}{true, label})
	})
}
