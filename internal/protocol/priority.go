package protocol

import (
	"fmt"
	"strings"
)

const (
	PeerPriorityPrimary    = "primary"
	PeerPriorityStandard   = "standard"
	PeerPriorityOnDemand   = "on_demand"
	PeerPriorityClientOnly = "client_only"

	DefaultWeightPrimary    = 100
	DefaultWeightStandard   = 60
	DefaultWeightOnDemand   = 20
	DefaultWeightClientOnly = 0

	MaxPeerPriorityWeight = 1000
)

func NormalizePriorityTier(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	switch s {
	case "":
		return "", nil
	case PeerPriorityPrimary, PeerPriorityStandard, PeerPriorityOnDemand, PeerPriorityClientOnly:
		return s, nil
	default:
		return "", fmt.Errorf("invalid priorityTier %q (expected primary, standard, on_demand, or client_only)", v)
	}
}

func EffectivePriorityTier(v string) string {
	norm, err := NormalizePriorityTier(v)
	if err != nil || norm == "" {
		return PeerPriorityStandard
	}
	return norm
}

func DefaultPriorityWeight(tier string) int {
	switch EffectivePriorityTier(tier) {
	case PeerPriorityPrimary:
		return DefaultWeightPrimary
	case PeerPriorityOnDemand:
		return DefaultWeightOnDemand
	case PeerPriorityClientOnly:
		return DefaultWeightClientOnly
	default:
		return DefaultWeightStandard
	}
}

func ValidatePriorityWeight(weight int) error {
	if weight < 0 || weight > MaxPeerPriorityWeight {
		return fmt.Errorf("priorityWeight must be between 0 and %d", MaxPeerPriorityWeight)
	}
	return nil
}

func EffectivePriorityWeight(tier string, override int) int {
	effTier := EffectivePriorityTier(tier)
	if effTier == PeerPriorityClientOnly {
		return DefaultWeightClientOnly
	}
	if override > 0 {
		if override > MaxPeerPriorityWeight {
			return MaxPeerPriorityWeight
		}
		return override
	}
	return DefaultPriorityWeight(effTier)
}
