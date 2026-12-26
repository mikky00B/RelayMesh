package adapters

import (
	"context"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
)

// NewAntigravityAdapter returns the built-in Google Antigravity driver.
func NewAntigravityAdapter(cfg CLIConfig) adapter.AgentAdapter {
	if cfg.Binary == "" {
		cfg.Binary = "agy"
	}
	if len(cfg.BaseArgs) == 0 && cfg.PromptFlag == "" {
		cfg.BaseArgs = []string{"--dangerously-skip-permissions"}
		cfg.PromptFlag = "--print"
	}
	return NewCLIDriver(adapter.Manifest{
		ID:                "antigravity",
		AdapterName:       "@relaymesh/adapter-antigravity",
		DisplayName:       "Google Antigravity",
		Version:           "0.1.0",
		WakeMode:          adapter.WakePushRPC,
		DefaultTrustTier:  core.TrustT1Sandboxed,
		Capabilities:      []string{"architect", "code_edit", "ui_verify", "orchestrate"},
		SupportsWorktrees: true,
		SupportsStreaming: true,
	}, cfg)
}

// NewCodexAdapter returns the built-in OpenAI Codex CLI driver.
func NewCodexAdapter(cfg CLIConfig) adapter.AgentAdapter {
	if cfg.Binary == "" {
		cfg.Binary = "codex"
	}
	if len(cfg.BaseArgs) == 0 {
		cfg.BaseArgs = []string{"exec"}
	}
	return NewCLIDriver(adapter.Manifest{
		ID:                "codex",
		AdapterName:       "@relaymesh/adapter-codex",
		DisplayName:       "OpenAI Codex CLI",
		Version:           "0.1.0",
		WakeMode:          adapter.WakePushCLI,
		DefaultTrustTier:  core.TrustT1Sandboxed,
		Capabilities:      []string{"code_edit", "run_tests", "patch"},
		SupportsWorktrees: true,
		SupportsStreaming: true,
	}, cfg)
}

// NewZCodeAdapter returns the built-in ZCode (GLM-5.x) CLI driver.
func NewZCodeAdapter(cfg CLIConfig) adapter.AgentAdapter {
	if cfg.Binary == "" {
		cfg.Binary = "zcode"
	}
	return NewCLIDriver(adapter.Manifest{
		ID:                "zcode",
		AdapterName:       "@relaymesh/adapter-zcode",
		DisplayName:       "ZCode (GLM-5.x)",
		Version:           "0.1.0",
		WakeMode:          adapter.WakePushCLI,
		DefaultTrustTier:  core.TrustT1Sandboxed,
		Capabilities:      []string{"code_edit", "code_review", "glm"},
		SupportsWorktrees: true,
		SupportsStreaming: true,
	}, cfg)
}

// NewMuseAdapter returns the built-in Muse Code CLI driver (Muse AI Web connects via remote cloud MCP).
func NewMuseAdapter(cfg CLIConfig) adapter.AgentAdapter {
	if cfg.Binary == "" {
		cfg.Binary = "muse-code"
	}
	return NewCLIDriver(adapter.Manifest{
		ID:                "muse",
		AdapterName:       "@relaymesh/adapter-muse",
		DisplayName:       "Muse Code CLI",
		Version:           "0.1.0",
		WakeMode:          adapter.WakePushCLI,
		DefaultTrustTier:  core.TrustT1Sandboxed,
		Capabilities:      []string{"planning", "code_edit", "reasoning"},
		SupportsWorktrees: true,
		SupportsStreaming: false,
	}, cfg)
}

// MCPGenericAdapter supports any pull-only MCP client (Claude Code, Cursor, Gemini CLI, Grok, ChatGPT Web).
type MCPGenericAdapter struct {
	manifest adapter.Manifest
}

// NewMCPGenericAdapter returns the generic pull_mcp_only driver.
func NewMCPGenericAdapter() adapter.AgentAdapter {
	return &MCPGenericAdapter{
		manifest: adapter.Manifest{
			ID:                "mcp-generic",
			AdapterName:       "@relaymesh/adapter-mcp-generic",
			DisplayName:       "Generic MCP Client (Pull-Only)",
			Version:           "0.1.0",
			WakeMode:          adapter.WakePullMCPOnly,
			DefaultTrustTier:  core.TrustT0Untrusted,
			Capabilities:      []string{"mcp", "general"},
			SupportsWorktrees: false,
			SupportsStreaming: false,
		},
	}
}

func (m *MCPGenericAdapter) Manifest() adapter.Manifest { return m.manifest }
func (m *MCPGenericAdapter) Probe(_ context.Context) (adapter.ProbeResult, error) {
	return adapter.ProbeResult{AdapterID: m.manifest.ID, Available: true, Details: "pull_mcp_only endpoint ready"}, nil
}
func (m *MCPGenericAdapter) Register(_ context.Context, _ map[string]any) (adapter.Manifest, error) {
	return m.manifest, nil
}
func (m *MCPGenericAdapter) CanWakeAutonomously() bool { return false }
func (m *MCPGenericAdapter) Wake(_ context.Context, _ adapter.WakePayload) (adapter.WakeAck, error) {
	return adapter.WakeAck{Accepted: false, FallbackReason: "pull_mcp_only"}, nil
}
func (m *MCPGenericAdapter) Cancel(_ context.Context, _ string) error { return nil }
func (m *MCPGenericAdapter) Teardown(_ context.Context) error         { return nil }

// DefaultRegistry returns a Registry preloaded with all 5 built-in drivers.
func DefaultRegistry() *adapter.Registry {
	reg := adapter.NewRegistry()
	_ = reg.Add(NewAntigravityAdapter(CLIConfig{}))
	_ = reg.Add(NewCodexAdapter(CLIConfig{}))
	_ = reg.Add(NewZCodeAdapter(CLIConfig{}))
	_ = reg.Add(NewMuseAdapter(CLIConfig{}))
	_ = reg.Add(NewMCPGenericAdapter())
	return reg
}
