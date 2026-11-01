package httpserver

import (
	"encoding/json"
	"net/http"
	"sort"

	"github.com/domostack/arbiter/internal/store"
)

// snapshotDocument is the frozen loopback policy JSON.
// It carries no Killswitch field, Gatekeeper field, secret, or queue bound.
type snapshotDocument struct {
	V     int            `json:"v"`
	Hosts []snapshotHost `json:"hosts"`
}

type snapshotHost struct {
	PolicyHost             string  `json:"policy_host"`
	Mode                   string  `json:"mode"`
	Capacity               *int    `json:"capacity,omitempty"`
	LeakNum                *int    `json:"leak_num,omitempty"`
	LeakDen                *int    `json:"leak_den,omitempty"`
	DistinctPathRetentionS *int    `json:"distinct_path_retention_s,omitempty"`
	CooldownS              *[4]int `json:"cooldown_s,omitempty"`
	YellowPairWindowS      *int    `json:"yellow_pair_window_s,omitempty"`
	YellowQuietS           *int    `json:"yellow_quiet_s,omitempty"`
}

// HandleBehavioralPolicy serves GET /api/v1/behavioral-policy from the policy cache.
// There is no request body and no query. A body is ignored.
func (h *Handlers) HandleBehavioralPolicy(w http.ResponseWriter, r *http.Request) {
	policies, err := h.cache.GetAll()
	if err != nil {
		h.logger.Error().Err(err).Msg("failed to load behavioral policy")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	doc := buildSnapshot(policies)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(doc)
}

func buildSnapshot(policies []*store.HostPolicy) snapshotDocument {
	hosts := make([]snapshotHost, 0, len(policies))
	for _, policy := range policies {
		if policy == nil || policy.Host == "" {
			continue
		}
		mode := policy.BehavioralMode
		if mode == "" {
			mode = "shadow"
		}
		hosts = append(hosts, snapshotHost{
			PolicyHost:             policyHost(policy.Host),
			Mode:                   mode,
			Capacity:               policy.Capacity,
			LeakNum:                policy.LeakNum,
			LeakDen:                policy.LeakDen,
			DistinctPathRetentionS: policy.DistinctPathRetentionS,
			CooldownS:              policy.CooldownS,
			YellowPairWindowS:      policy.YellowPairWindowS,
			YellowQuietS:           policy.YellowQuietS,
		})
	}
	sort.Slice(hosts, func(i, j int) bool {
		if hosts[i].PolicyHost == hosts[j].PolicyHost {
			return hosts[i].Mode < hosts[j].Mode
		}
		return hosts[i].PolicyHost < hosts[j].PolicyHost
	})
	return snapshotDocument{V: 1, Hosts: hosts}
}
