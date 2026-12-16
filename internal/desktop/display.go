package desktop

import (
	"strconv"
	"strings"
)

type DisplayInfo struct {
	ID            string  `json:"id"`
	Index         int     `json:"index"`
	Name          string  `json:"name"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	LogicalWidth  float64 `json:"logicalWidth"`
	LogicalHeight float64 `json:"logicalHeight"`
	LogicalX      float64 `json:"logicalX"`
	LogicalY      float64 `json:"logicalY"`
	Primary       bool    `json:"primary"`
	Active        bool    `json:"active"`
}

func resolveActiveDisplay(displays []DisplayInfo, activeID string) (string, *DisplayInfo, []DisplayInfo) {
	if len(displays) == 0 {
		return "", nil, nil
	}
	out := make([]DisplayInfo, len(displays))
	copy(out, displays)
	wanted := strings.TrimSpace(activeID)
	chosenIdx := -1
	if wanted != "" && !strings.EqualFold(wanted, "primary") {
		for i := range out {
			if out[i].ID == wanted {
				chosenIdx = i
				break
			}
		}
		if chosenIdx < 0 {
			if idx, err := strconv.Atoi(wanted); err == nil && idx >= 0 && idx < len(out) {
				chosenIdx = idx
			}
		}
	}
	if chosenIdx < 0 {
		for i := range out {
			if out[i].Primary {
				chosenIdx = i
				break
			}
		}
	}
	if chosenIdx < 0 {
		chosenIdx = 0
	}
	for i := range out {
		out[i].Active = (i == chosenIdx)
	}
	chosen := out[chosenIdx]
	return chosen.ID, &chosen, out
}
