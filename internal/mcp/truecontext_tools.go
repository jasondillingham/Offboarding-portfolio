package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// check_prontoforms — Check if a user has a ProntoForms/TrueContext account.
func (s *Server) registerCheckProntoForms() {
	type Input struct {
		Search string `json:"search" jsonschema:"Name or email to search for in TrueContext (partial match)"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "check_prontoforms",
			Description: "Check if a user has a ProntoForms/TrueContext account. Searches by name or email. If found, the user needs to be deactivated manually in the TrueContext admin portal. Primarily relevant for drivers.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Search == "" {
				return errResult("search is required"), nil, nil
			}
			if s.tcClient == nil {
				return errResult("TrueContext client not configured — check ../configs/prontoforms_config.json"), nil, nil
			}

			matches, err := s.tcClient.FindUser(in.Search)
			if err != nil {
				return errResult(fmt.Sprintf("TrueContext search failed: %v", err)), nil, nil
			}

			if len(matches) == 0 {
				return okResult(fmt.Sprintf("No TrueContext/ProntoForms account found for %q — no action needed.", in.Search)), nil, nil
			}

			var lines []string
			lines = append(lines, fmt.Sprintf("Found %d TrueContext/ProntoForms account(s) matching %q:", len(matches), in.Search))
			for _, u := range matches {
				lines = append(lines, fmt.Sprintf("  - %s %s (username: %s, email: %s, role: %s, last login: %s)",
					u.FirstName, u.LastName, u.Username, u.Email, u.Role, u.LastLoginDate))
			}
			lines = append(lines, "")
			lines = append(lines, "ACTION REQUIRED: Deactivate this user in the TrueContext admin portal (manual step).")
			lines = append(lines, "The delivery scoreboard will stop showing them automatically once they have no new submissions.")

			return okResult(strings.Join(lines, "\n")), nil, nil
		},
	)
}
