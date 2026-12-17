package protocol

import (
	"fmt"
	"strings"
)

const PeerPriorityPrimary, PeerPriorityStandard, PeerPriorityOnDemand, PeerPriorityClientOnly, DefaultWeightPrimary, DefaultWeightStandard, DefaultWeightOnDemand, DefaultWeightClientOnly, MaxPeerPriorityWeight = "primary", "standard", "on_demand", "client_only", 100, 60, 20, 0, 1000

func NormalizePriorityTier(v string) (string, error) {
	switch v {
	case "", PeerPriorityPrimary, PeerPriorityStandard, PeerPriorityOnDemand, PeerPriorityClientOnly:
		return v, nil
	}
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
	return zzPick(err != nil || norm == "", PeerPriorityStandard, norm)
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
		return zzPick(override > MaxPeerPriorityWeight, MaxPeerPriorityWeight, override)
	}
	return DefaultPriorityWeight(effTier)
}
