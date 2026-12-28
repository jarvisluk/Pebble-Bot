package harness

import "strings"

type steerReadTracker struct {
	awaiting        bool
	boundaryReached bool
	preOpenTools    map[string]bool
	preMsgID        string
}

func (t *steerReadTracker) begin(openToolIDs []string, currentMsgID string) {
	t.awaiting = true
	t.boundaryReached = false
	t.preMsgID = strings.TrimSpace(currentMsgID)
	t.preOpenTools = nil
	if len(openToolIDs) > 0 {
		t.preOpenTools = make(map[string]bool, len(openToolIDs))
		for _, id := range openToolIDs {
			if id = strings.TrimSpace(id); id != "" {
				t.preOpenTools[id] = true
			}
		}
		if len(t.preOpenTools) == 0 {
			t.preOpenTools = nil
		}
	}
}

func (t *steerReadTracker) markToolClosed(toolID string) {
	if !t.awaiting {
		return
	}
	if len(t.preOpenTools) > 0 {
		if id := strings.TrimSpace(toolID); id == "" {
			t.preOpenTools = nil
			t.boundaryReached = true
		} else {
			delete(t.preOpenTools, id)
			if len(t.preOpenTools) == 0 {
				t.preOpenTools = nil
				t.boundaryReached = true
			}
		}
		return
	}
	t.boundaryReached = true
}

func (t *steerReadTracker) markStepBoundary() {
	if !t.awaiting {
		return
	}
	if len(t.preOpenTools) == 0 {
		t.boundaryReached = true
	}
}

func (t *steerReadTracker) markPriorPromptCompleted() {
	if !t.awaiting {
		return
	}
	t.preOpenTools = nil
	t.boundaryReached = true
}

func (t *steerReadTracker) reset() {
	t.awaiting = false
	t.boundaryReached = false
	t.preOpenTools = nil
	t.preMsgID = ""
}

func (t *steerReadTracker) confirmConsumed(cb func()) {
	if !t.awaiting {
		return
	}
	t.awaiting = false
	t.boundaryReached = false
	t.preOpenTools = nil
	t.preMsgID = ""
	if cb != nil {
		cb()
	}
}

func (t *steerReadTracker) onAgentActivity(msgID string, cb func()) {
	if !t.awaiting {
		return
	}
	if len(t.preOpenTools) > 0 {
		return
	}
	if t.boundaryReached {
		t.confirmConsumed(cb)
		return
	}
	if id := strings.TrimSpace(msgID); id != "" && t.preMsgID != "" && id != t.preMsgID {
		t.confirmConsumed(cb)
	}
}
