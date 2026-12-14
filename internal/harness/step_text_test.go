package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACPTurnAccumulatorAsyncWakeupMessageIDBreak(t *testing.T) {
	t.Parallel()
	var streamed strings.Builder
	breaks := 0
	acc := &acpTurnAccumulator{
		opts: RunOptions{
			OnText:      func(c string) { streamed.WriteString(c) },
			OnTextBreak: func() { breaks++ },
		},
	}

	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "tool_call",
		ToolCallID:    "call-1",
		Title:         "eagle_pos.py",
		Status:        "in_progress",
	})
	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "agent_message_chunk",
		MessageID:     "step-2",
		Content:       json.RawMessage(`{"type":"text","text":"I'm waiting for eagle_pos.py to finish."}`),
	})
	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "tool_call",
		ToolCallID:    "call-2",
		Title:         "eagle_say.py",
		Status:        "in_progress",
	})
	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "tool_call_update",
		ToolCallID:    "call-2",
		Title:         "eagle_say.py",
		Status:        "completed",
	})
	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "agent_message_chunk",
		MessageID:     "step-4",
		Content:       json.RawMessage(`{"type":"text","text":"Waiting for eagle_say.py to finish."}`),
	})
	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "agent_message_chunk",
		MessageID:     "step-6",
		Content:       json.RawMessage(`{"type":"text","text":"\n\n12-13 14:00 Daily Report\nBody line"}`),
	})

	want := "12-13 14:00 Daily Report\nBody line"
	if got := acc.text(); got != want {
		t.Fatalf("acc.text() = %q, want %q", got, want)
	}
	if breaks != 2 {
		t.Fatalf("OnTextBreak count = %d, want 2", breaks)
	}
	if len(acc.tools) != 2 {
		t.Fatalf("tools = %v, want 2 unique tools", acc.tools)
	}
	if !strings.Contains(streamed.String(), "Waiting for eagle_say.py") || !strings.Contains(streamed.String(), want) {
		t.Fatalf("OnText missing streamed chunks: %q", streamed.String())
	}
}

func TestACPTurnAccumulatorTerminalToolUpdateAndThoughtBreakWithoutMessageID(t *testing.T) {
	t.Parallel()

	t.Run("terminal_tool_call_update", func(t *testing.T) {
		t.Parallel()
		breaks := 0
		acc := &acpTurnAccumulator{
			opts: RunOptions{
				OnTextBreak: func() { breaks++ },
			},
		}
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "tool_call",
			ToolCallID:    "tc-1",
			Title:         "run_command",
			Status:        "in_progress",
		})
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_message_chunk",
			Content:       json.RawMessage(`{"type":"text","text":"Waiting for background command..."}`),
		})
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "tool_call_update",
			ToolCallID:    "tc-1",
			Title:         "run_command",
			Status:        "completed",
		})
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_message_chunk",
			Content:       json.RawMessage(`{"type":"text","text":"Final answer"}`),
		})
		if got := acc.text(); got != "Final answer" {
			t.Fatalf("acc.text() = %q, want %q", got, "Final answer")
		}
		if breaks != 1 {
			t.Fatalf("OnTextBreak count = %d, want 1", breaks)
		}
		if len(acc.tools) != 1 {
			t.Fatalf("tools = %v, want 1", acc.tools)
		}
	})

	t.Run("thought_chunk_after_prose", func(t *testing.T) {
		t.Parallel()
		breaks := 0
		acc := &acpTurnAccumulator{
			opts: RunOptions{
				OnTextBreak: func() { breaks++ },
			},
		}
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_message_chunk",
			Content:       json.RawMessage(`{"type":"text","text":"Waiting..."}`),
		})
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_thought_chunk",
			Content:       json.RawMessage(`{"type":"text","text":"Evaluating result"}`),
		})
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_message_chunk",
			Content:       json.RawMessage(`{"type":"text","text":"NO_REPLY"}`),
		})
		if got := acc.text(); got != "NO_REPLY" {
			t.Fatalf("acc.text() = %q, want %q", got, "NO_REPLY")
		}
		if breaks != 1 {
			t.Fatalf("OnTextBreak count = %d, want 1", breaks)
		}
	})
}

func TestACPTurnAccumulatorFallbackAndSameMessageID(t *testing.T) {
	t.Parallel()

	t.Run("fallback_when_no_post_tool_text", func(t *testing.T) {
		t.Parallel()
		acc := &acpTurnAccumulator{}
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_message_chunk",
			MessageID:     "step-1",
			Content:       json.RawMessage(`{"type":"text","text":"Running cleanup."}`),
		})
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "tool_call",
			ToolCallID:    "tc-1",
			Title:         "bash",
		})
		if got := acc.text(); got != "Running cleanup." {
			t.Fatalf("acc.text() = %q, want %q", got, "Running cleanup.")
		}
	})

	t.Run("same_message_id_multi_chunk_preserved", func(t *testing.T) {
		t.Parallel()
		breaks := 0
		acc := &acpTurnAccumulator{
			opts: RunOptions{
				OnTextBreak: func() { breaks++ },
			},
		}
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_message_chunk",
			MessageID:     "step-1",
			Content:       json.RawMessage(`{"type":"text","text":"Paragraph 1.\n\n"}`),
		})
		acc.applyUpdate(acpSessionUpdate{
			SessionUpdate: "agent_message_chunk",
			MessageID:     "step-1",
			Content:       json.RawMessage(`{"type":"text","text":"Paragraph 2."}`),
		})
		if got := acc.text(); got != "Paragraph 1.\n\nParagraph 2." {
			t.Fatalf("acc.text() = %q, want %q", got, "Paragraph 1.\n\nParagraph 2.")
		}
		if breaks != 0 {
			t.Fatalf("OnTextBreak count = %d, want 0", breaks)
		}
	})
}

func TestCodexAppServerReturnsFinalAgentMessageOnly(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	fakeCodex := filepath.Join(tmp, "codex")
	script := `#!/bin/sh
if [ "$1" = "app-server" ]; then
  while IFS= read -r line; do
    id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
    case "$line" in
      *'"method":"initialize"'*)
        printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
        ;;
      *'"method":"thread/start"'*)
        printf '{"id":%s,"result":{"thread":{"id":"th-final-1"}}}\n' "$id"
        ;;
      *'"method":"turn/start"'*)
        printf '{"id":%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
        printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-final-1","itemId":"m1","delta":"Waiting for script..."}}\n'
        printf '{"method":"item/completed","params":{"threadId":"th-final-1","turnId":"turn-1","item":{"type":"agentMessage","text":"Waiting for script..."}}}\n'
        printf '{"method":"item/started","params":{"threadId":"th-final-1","item":{"type":"commandExecution"}}}\n'
        printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-final-1","itemId":"m2","delta":"Final "}}\n'
        printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-final-1","itemId":"m2","delta":"summary"}}\n'
        printf '{"method":"item/completed","params":{"threadId":"th-final-1","turnId":"turn-1","item":{"type":"agentMessage","text":"Final summary"}}}\n'
        printf '{"method":"turn/completed","params":{"threadId":"th-final-1","turn":{"id":"turn-1","status":"completed"}}}\n'
        ;;
    esac
  done
fi
`
	if err := os.WriteFile(fakeCodex, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewCodexHarness()
	h.binary = fakeCodex
	h.appServerSupported = map[string]bool{fakeCodex: true}
	defer h.Close()

	breaks := 0
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:         config.BotConfig{ID: "cx-final", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt:      "run",
		NoPool:      true,
		OnTextBreak: func() { breaks++ },
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "Final summary" {
		t.Fatalf("res.Text = %q, want %q", res.Text, "Final summary")
	}
	if breaks != 1 {
		t.Fatalf("OnTextBreak count = %d, want 1", breaks)
	}
}

func TestPiReturnsFinalAssistantStepOnly(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-pi.sh")
	sh := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Waiting..."}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Waiting..."}]}}\n'
      printf '{"type":"tool_execution_start","toolName":"bash"}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Final answer"}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Final answer"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	breaks := 0
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:         config.BotConfig{ID: "pi-final", Workspace: dir},
		Prompt:      "run",
		NoPool:      true,
		OnTextBreak: func() { breaks++ },
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "Final answer" {
		t.Fatalf("res.Text = %q, want %q", res.Text, "Final answer")
	}
	if breaks != 1 {
		t.Fatalf("OnTextBreak count = %d, want 1", breaks)
	}
}
