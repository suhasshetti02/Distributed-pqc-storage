package main

import (
	"fmt"
	"strings"
	"time"
)

type PolicyRecommendationRequest struct {
	Importance        string `json:"importance"`        // "critical" | "high" | "normal" | "archival"
	SizeEstimate      int64  `json:"sizeEstimate"`      // in bytes
	RequiredTolerance int    `json:"requiredTolerance"` // 0, 1, 2, 3
	AccessFrequency   string `json:"accessFrequency"`   // "frequent" | "infrequent" | "rare"
	PerformanceGoal   string `json:"performanceGoal"`   // "throughput" | "capacity" | "balanced"
}

type PolicyRecommendation struct {
	RecommendedPolicy string   `json:"recommendedPolicy"`
	RecommendedPool   string   `json:"recommendedPool"`
	RecommendedTier   string   `json:"recommendedTier"`
	Efficiency        float64  `json:"efficiency"`
	Overhead          float64  `json:"overhead"`
	FailureTolerance  int      `json:"failureTolerance"`
	Rationale         []string `json:"rationale"`
	Warnings          []string `json:"warnings"`
	Achievable        bool     `json:"achievable"`
}

type OptimizationRecommendation struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`     // "tier_migration" | "pool_rebalance" | "overcommit_alert" | "capacity_warning"
	Severity    string    `json:"severity"` // "info" | "warning" | "critical"
	Target      string    `json:"target"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	SavingsEst  int64     `json:"savingsEst"`
	Actionable  bool      `json:"actionable"`
	CreatedAt   time.Time `json:"createdAt"`
}

type PolicyAdvisor struct {
	meta  *MetadataStore
	fs    *FileServer
	pools *PoolManager
}

func NewPolicyAdvisor(meta *MetadataStore, fs *FileServer, pools *PoolManager) *PolicyAdvisor {
	return &PolicyAdvisor{
		meta:  meta,
		fs:    fs,
		pools: pools,
	}
}

func (pa *PolicyAdvisor) Recommend(req PolicyRecommendationRequest) (*PolicyRecommendation, error) {
	activeNodes := len(pa.fs.Peers()) + 1 // local node + peers
	// Exclude standby hot spare from normal allocation calculation
	activeNodesWithoutSpare := activeNodes
	for _, p := range pa.fs.Peers() {
		if pa.fs.recovery.IsStandbySpare(p) {
			activeNodesWithoutSpare--
			break
		}
	}
	if activeNodesWithoutSpare < 1 {
		activeNodesWithoutSpare = 1
	}

	rec := &PolicyRecommendation{
		Rationale:  make([]string, 0),
		Warnings:   make([]string, 0),
		Achievable: true,
	}

	// 1. Evaluate Target Policy based on Importance and Node Count
	importance := strings.ToLower(strings.TrimSpace(req.Importance))
	if importance == "" {
		importance = "normal"
	}

	switch importance {
	case "critical":
		if activeNodesWithoutSpare >= 5 {
			rec.RecommendedPolicy = "rs-3-2"
			rec.Rationale = append(rec.Rationale, "Critical objects require at least 2 node failure tolerance; recommending RS(3+2).")
		} else if activeNodesWithoutSpare >= 3 {
			rec.RecommendedPolicy = "replication-3"
			rec.Rationale = append(rec.Rationale, "High fault tolerance needed on smaller mesh; recommending 3x triple mirror replication.")
		} else {
			rec.RecommendedPolicy = "replication-2"
			rec.Warnings = append(rec.Warnings, fmt.Sprintf("Cluster has only %d active nodes; requested 2-node tolerance cannot be guaranteed.", activeNodesWithoutSpare))
			rec.Achievable = false
		}

	case "high":
		if req.PerformanceGoal == "throughput" && activeNodesWithoutSpare >= 2 {
			rec.RecommendedPolicy = "replication-2"
			rec.Rationale = append(rec.Rationale, "High priority with throughput goal benefits from direct 2x mirror reads.")
		} else if activeNodesWithoutSpare >= 5 {
			rec.RecommendedPolicy = "rs-3-2"
			rec.Rationale = append(rec.Rationale, "High importance balances 2-node tolerance and 60% storage efficiency under RS(3+2).")
		} else if activeNodesWithoutSpare >= 4 {
			rec.RecommendedPolicy = "rs-3-1"
			rec.Rationale = append(rec.Rationale, "Balanced 4-node fabric tolerates 1 node failure with 75% efficiency.")
		} else {
			rec.RecommendedPolicy = "replication-2"
		}

	case "archival":
		if activeNodesWithoutSpare >= 6 {
			rec.RecommendedPolicy = "rs-4-2"
			rec.Rationale = append(rec.Rationale, "Archival storage on 6 nodes optimizes density with RS(4+2) (66.7% efficiency).")
		} else if activeNodesWithoutSpare >= 5 {
			rec.RecommendedPolicy = "rs-3-2"
			rec.Rationale = append(rec.Rationale, "Standard RS(3+2) maximizes archival density while maintaining 2-node safety.")
		} else {
			rec.RecommendedPolicy = "rs-3-1"
		}

	default: // "normal"
		if req.SizeEstimate < 64*1024 { // Tiny files under 64KB
			rec.RecommendedPolicy = "replication-2"
			rec.Rationale = append(rec.Rationale, "Small files under 64 KB have negligible overhead under 2x replication.")
		} else if activeNodesWithoutSpare >= 5 {
			rec.RecommendedPolicy = "rs-3-2"
			rec.Rationale = append(rec.Rationale, "Standard workload on healthy 5+ node fabric defaults to balanced RS(3+2).")
		} else if activeNodesWithoutSpare >= 4 {
			rec.RecommendedPolicy = "rs-3-1"
		} else {
			rec.RecommendedPolicy = "replication-2"
		}
	}

	if req.SizeEstimate < 0 || req.SizeEstimate > 1<<50 || req.RequiredTolerance < 0 {
		return nil, fmt.Errorf("invalid size or tolerance")
	}
	chosen, _ := GetProtectionPolicy(rec.RecommendedPolicy)
	if chosen.RequiredNodes > activeNodesWithoutSpare || chosen.FailureTolerance < req.RequiredTolerance {
		rec.Rationale = nil
		rec.Achievable = false
		for _, name := range []string{"rs-6-3", "rs-4-2", "rs-3-2", "replication-3", "replication-2", "single"} {
			candidate, _ := GetProtectionPolicy(name)
			if candidate.RequiredNodes > activeNodesWithoutSpare {
				continue
			}
			rec.RecommendedPolicy = name
			rec.Achievable = candidate.FailureTolerance >= req.RequiredTolerance
			rec.Rationale = append(rec.Rationale, fmt.Sprintf("%d eligible nodes support %s with tolerance for %d losses.", activeNodesWithoutSpare, name, candidate.FailureTolerance))
			break
		}
		if !rec.Achievable {
			rec.Warnings = append(rec.Warnings, "Requested failure tolerance is unavailable.")
		}
	}
	// 2. Fetch Policy Details
	pol, err := GetProtectionPolicy(rec.RecommendedPolicy)
	if err == nil {
		rec.Efficiency = pol.Efficiency
		rec.Overhead = pol.Overhead
		rec.FailureTolerance = pol.FailureTolerance
	}

	// 3. Evaluate Storage Tier
	freq := strings.ToLower(strings.TrimSpace(req.AccessFrequency))
	if freq == "frequent" || req.PerformanceGoal == "throughput" {
		rec.RecommendedTier = "hot"
		rec.Rationale = append(rec.Rationale, "Frequent access patterns placed on NVMe hot tier (nodes 1-2).")
	} else if freq == "rare" || importance == "archival" {
		rec.RecommendedTier = "cold"
		rec.Rationale = append(rec.Rationale, "Low access frequency routed to archival cold tier (nodes 5-6).")
	} else {
		rec.RecommendedTier = "warm"
		rec.Rationale = append(rec.Rationale, "Standard access frequency assigned to balanced warm tier (nodes 3-4).")
	}

	rec.RecommendedPool = "default"
	if pa.pools != nil {
		rec.RecommendedPool = ""
		for _, pool := range pa.pools.ListPools() {
			if pool.ID != "default" && pool.ProtectionPolicy != pol.Name {
				continue
			}
			if checkCapacity(pool, req.SizeEstimate, protectedBytes(pol, req.SizeEstimate)) != nil {
				continue
			}
			rec.RecommendedPool = pool.ID
			if pool.Tier == rec.RecommendedTier {
				break
			}
		}
		if rec.RecommendedPool == "" {
			rec.Achievable = false
			rec.Warnings = append(rec.Warnings, "No pool can admit this protected object.")
		}
	}
	return rec, nil
}

func (pa *PolicyAdvisor) GetOptimizationRecommendations() ([]OptimizationRecommendation, error) {
	recs := make([]OptimizationRecommendation, 0)
	now := time.Now().UTC()

	// 1. Scan for Cold Objects residing in Hot Tier
	files, err := pa.meta.GetAll()
	if err == nil {
		coldCutoff := now.Add(-7 * 24 * time.Hour)
		var coldBytesInHot int64
		var coldCount int
		for _, f := range files {
			if f.Tier == "hot" && f.AccessCount < 2 && f.LastAccessedAt.Before(coldCutoff) {
				coldBytesInHot += f.OriginalSize
				coldCount++
			}
		}
		if coldCount > 0 {
			recs = append(recs, OptimizationRecommendation{
				ID:          fmt.Sprintf("opt-tier-%d", now.UnixNano()),
				Type:        "tier_migration",
				Severity:    "info",
				Target:      "hot-tier",
				Title:       fmt.Sprintf("Demote %d idle objects from Hot to Cold Tier", coldCount),
				Description: fmt.Sprintf("%d objects totaling %d bytes have not been accessed in over 7 days. Migrating to cold tier frees NVMe space.", coldCount, coldBytesInHot),
				SavingsEst:  coldBytesInHot,
				Actionable:  true,
				CreatedAt:   now,
			})
		}
	}

	// 2. Scan Storage Pools for Overcommitment / Capacity Warnings
	if pa.pools != nil {
		for _, p := range pa.pools.ListPools() {
			if p.PhysicalCapacity > 0 {
				usedPct := float64(p.ConsumedCapacity) / float64(p.PhysicalCapacity) * 100
				if usedPct > 85 {
					recs = append(recs, OptimizationRecommendation{
						ID:          fmt.Sprintf("opt-cap-%s", p.ID),
						Type:        "capacity_warning",
						Severity:    "critical",
						Target:      p.ID,
						Title:       fmt.Sprintf("Pool %q physical capacity at %.1f%%", p.Name, usedPct),
						Description: fmt.Sprintf("Pool has consumed %d of %d bytes raw capacity. Immediate expansion or GC recommended.", p.ConsumedCapacity, p.PhysicalCapacity),
						Actionable:  false,
						CreatedAt:   now,
					})
				} else if p.ProvisioningMode == ProvisioningThin && p.AllocatedCapacity > p.PhysicalCapacity {
					overcommit := float64(p.AllocatedCapacity) / float64(p.PhysicalCapacity)
					if overcommit > p.OvercommitRatio {
						recs = append(recs, OptimizationRecommendation{
							ID:          fmt.Sprintf("opt-overcommit-%s", p.ID),
							Type:        "overcommit_alert",
							Severity:    "warning",
							Target:      p.ID,
							Title:       fmt.Sprintf("Pool %q exceeds configured overcommit ratio (%.2fx > %.2fx)", p.Name, overcommit, p.OvercommitRatio),
							Description: "Thin provisioning commitments exceed safety margin. Restrict further thin reservations.",
							Actionable:  true,
							CreatedAt:   now,
						})
					}
				}
			}
		}
	}

	return recs, nil
}
