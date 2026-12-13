package main

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/klauspost/reedsolomon"
)

type ProtectionPolicy struct {
	Name             string  `json:"name"`
	Type             string  `json:"type"` // "replication" | "erasure"
	DataShards       int     `json:"dataShards"`
	ParityShards     int     `json:"parityShards"`
	TotalShards      int     `json:"totalShards"`
	RequiredNodes    int     `json:"requiredNodes"`
	FailureTolerance int     `json:"failureTolerance"`
	Overhead         float64 `json:"overhead"`
	Efficiency       float64 `json:"efficiency"`
	Description      string  `json:"description"`
}

var policies = map[string]ProtectionPolicy{
	"single": {
		Name:             "single",
		Type:             "replication",
		DataShards:       1,
		ParityShards:     0,
		TotalShards:      1,
		RequiredNodes:    1,
		FailureTolerance: 0,
		Overhead:         1.0,
		Efficiency:       1.0,
		Description:      "Single copy without redundancy. 0 node failure tolerance.",
	},
	"replication-2": {
		Name:             "replication-2",
		Type:             "replication",
		DataShards:       1,
		ParityShards:     1,
		TotalShards:      2,
		RequiredNodes:    2,
		FailureTolerance: 1,
		Overhead:         2.0,
		Efficiency:       0.5,
		Description:      "2x synchronous mirror replication. Tolerates 1 node failure.",
	},
	"replication-3": {
		Name:             "replication-3",
		Type:             "replication",
		DataShards:       1,
		ParityShards:     2,
		TotalShards:      3,
		RequiredNodes:    3,
		FailureTolerance: 2,
		Overhead:         3.0,
		Efficiency:       0.333,
		Description:      "3x triple mirror replication. Tolerates 2 node failures.",
	},
	"rs-3-1": {
		Name:             "rs-3-1",
		Type:             "erasure",
		DataShards:       3,
		ParityShards:     1,
		TotalShards:      4,
		RequiredNodes:    4,
		FailureTolerance: 1,
		Overhead:         1.333,
		Efficiency:       0.75,
		Description:      "Reed-Solomon (3+1). High storage efficiency (75%), tolerates 1 node failure.",
	},
	"rs-3-2": {
		Name:             "rs-3-2",
		Type:             "erasure",
		DataShards:       3,
		ParityShards:     2,
		TotalShards:      5,
		RequiredNodes:    5,
		FailureTolerance: 2,
		Overhead:         1.667,
		Efficiency:       0.60,
		Description:      "Reed-Solomon (3+2) Default. Tolerates 2 node failures with 60% efficiency.",
	},
	"rs-4-2": {
		Name:             "rs-4-2",
		Type:             "erasure",
		DataShards:       4,
		ParityShards:     2,
		TotalShards:      6,
		RequiredNodes:    6,
		FailureTolerance: 2,
		Overhead:         1.5,
		Efficiency:       0.667,
		Description:      "Reed-Solomon (4+2). Balanced 6-node fabric tolerating 2 node failures.",
	},
	"rs-6-3": {
		Name:             "rs-6-3",
		Type:             "erasure",
		DataShards:       6,
		ParityShards:     3,
		TotalShards:      9,
		RequiredNodes:    9,
		FailureTolerance: 3,
		Overhead:         1.5,
		Efficiency:       0.667,
		Description:      "Reed-Solomon (6+3) High Redundancy. Tolerates 3 node failures across 9 nodes.",
	},
}

func DefaultProtectionPolicy() ProtectionPolicy {
	return policies["rs-3-2"]
}

func GetProtectionPolicy(name string) (ProtectionPolicy, error) {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return DefaultProtectionPolicy(), nil
	}
	p, ok := policies[name]
	if !ok {
		return ProtectionPolicy{}, fmt.Errorf("unknown protection policy %q (available: single, replication-2, replication-3, rs-3-1, rs-3-2, rs-4-2, rs-6-3)", name)
	}
	return p, nil
}

func ListProtectionPolicies() []ProtectionPolicy {
	order := []string{"single", "replication-2", "replication-3", "rs-3-1", "rs-3-2", "rs-4-2", "rs-6-3"}
	list := make([]ProtectionPolicy, 0, len(order))
	for _, k := range order {
		list = append(list, policies[k])
	}
	return list
}

func ValidatePolicyNodes(policy ProtectionPolicy, activeNodes int) error {
	if activeNodes < policy.RequiredNodes {
		return fmt.Errorf("policy %s requires at least %d distinct active nodes, but only %d are available",
			policy.Name, policy.RequiredNodes, activeNodes)
	}
	return nil
}

// EncodeDataWithPolicy splits and encodes data according to the policy.
func EncodeDataWithPolicy(policy ProtectionPolicy, data []byte) ([][]byte, error) {
	if policy.Type == "replication" {
		shards := make([][]byte, policy.TotalShards)
		for i := 0; i < policy.TotalShards; i++ {
			shards[i] = append([]byte(nil), data...)
		}
		return shards, nil
	}

	// Erasure coding
	padLen := policy.DataShards - (len(data) % policy.DataShards)
	if padLen == policy.DataShards {
		padLen = 0
	}
	padded := append([]byte(nil), data...)
	if padLen > 0 {
		padded = append(padded, make([]byte, padLen)...)
	}

	enc, err := reedsolomon.New(policy.DataShards, policy.ParityShards)
	if err != nil {
		return nil, fmt.Errorf("failed to init RS(%d,%d): %w", policy.DataShards, policy.ParityShards, err)
	}

	shards, err := enc.Split(padded)
	if err != nil {
		return nil, fmt.Errorf("failed to split RS data: %w", err)
	}

	if err := enc.Encode(shards); err != nil {
		return nil, fmt.Errorf("failed to encode RS parity: %w", err)
	}

	return shards, nil
}

// ReconstructDataWithPolicy joins/reconstructs surviving shards into plaintext.
func ReconstructDataWithPolicy(policy ProtectionPolicy, shards [][]byte, originalSize int64) ([]byte, error) {
	if policy.Type == "replication" {
		for _, s := range shards {
			if s != nil {
				if int64(len(s)) >= originalSize {
					return s[:originalSize], nil
				}
				return s, nil
			}
		}
		return nil, fmt.Errorf("no valid replication replicas available")
	}

	// Erasure coding
	have := 0
	for _, s := range shards {
		if s != nil {
			have++
		}
	}
	if have < policy.DataShards {
		return nil, fmt.Errorf("insufficient shards for policy %s: have %d, need at least %d", policy.Name, have, policy.DataShards)
	}

	enc, err := reedsolomon.New(policy.DataShards, policy.ParityShards)
	if err != nil {
		return nil, fmt.Errorf("failed to init RS(%d,%d): %w", policy.DataShards, policy.ParityShards, err)
	}

	if have < policy.TotalShards {
		if err := enc.Reconstruct(shards); err != nil {
			return nil, fmt.Errorf("erasure reconstruction failed: %w", err)
		}
	}

	var out bytes.Buffer
	if err := enc.Join(&out, shards, int(originalSize)); err != nil {
		return nil, fmt.Errorf("failed to join shards: %w", err)
	}

	return out.Bytes(), nil
}
