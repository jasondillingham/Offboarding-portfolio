package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// disable_ad_account — Disable the user's AD account via LDAP to lock them out immediately.
func (s *Server) registerDisableADAccount() {
	type Input struct {
		Username    string `json:"username" jsonschema:"AD sAMAccountName of the user to disable"`
		Description string `json:"description,omitempty" jsonschema:"Description to set on the account (e.g. 'Disabled 2026-03-20 - Ticket #222 - Name, Dept, Location')"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "disable_ad_account",
			Description: "Disable an Active Directory user account via LDAP to immediately lock them out. Optionally sets a description. Also removes the user from all security groups. This should be the FIRST step in offboarding.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Username == "" {
				return errResult("username is required"), nil, nil
			}
			if s.adClient == nil {
				return errResult("AD client not configured — check adlogin.json"), nil, nil
			}

			var steps []string

			// Disable the account
			dn, err := s.adClient.DisableUser(in.Username)
			if err != nil {
				if strings.Contains(err.Error(), "already disabled") {
					steps = append(steps, fmt.Sprintf("SKIP: Account %q is already disabled (DN: %s)", in.Username, dn))
				} else {
					return errResult(fmt.Sprintf("failed to disable %q: %v", in.Username, err)), nil, nil
				}
			} else {
				steps = append(steps, fmt.Sprintf("OK: Disabled account %q (DN: %s)", in.Username, dn))
			}

			// Set description if provided
			if in.Description != "" {
				if err := s.adClient.SetDescription(in.Username, in.Description); err != nil {
					steps = append(steps, fmt.Sprintf("WARN: Could not set description: %v", err))
				} else {
					steps = append(steps, fmt.Sprintf("OK: Set description: %s", in.Description))
				}
			}

			// Remove from all groups
			removed, errs, err := s.adClient.RemoveFromAllGroups(in.Username)
			if err != nil {
				steps = append(steps, fmt.Sprintf("WARN: Could not remove from groups: %v", err))
			} else {
				if len(removed) > 0 {
					steps = append(steps, fmt.Sprintf("OK: Removed from %d groups:", len(removed)))
					for _, g := range removed {
						steps = append(steps, fmt.Sprintf("  - %s", g))
					}
				} else {
					steps = append(steps, "OK: User was not in any groups")
				}
				if len(errs) > 0 {
					steps = append(steps, fmt.Sprintf("WARN: Failed to remove from %d groups:", len(errs)))
					for _, e := range errs {
						steps = append(steps, fmt.Sprintf("  - %s", e))
					}
				}
			}

			return okResult(strings.Join(steps, "\n")), nil, nil
		},
	)
}

// move_to_terminated_ou — Move the user to the Terminated OU in AD via LDAP.
func (s *Server) registerMoveToTerminatedOU() {
	type Input struct {
		Username string `json:"username" jsonschema:"AD sAMAccountName of the user to move"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "move_to_terminated_ou",
			Description: "Move a disabled AD user to the Terminated OU (OU=Terminated,OU=Domain Users,DC=example,DC=local) via LDAP. This OU syncs with Azure AD so shared mailboxes remain intact. Do this AFTER converting the mailbox to shared.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Username == "" {
				return errResult("username is required"), nil, nil
			}
			if s.adClient == nil {
				return errResult("AD client not configured — check adlogin.json"), nil, nil
			}

			targetOU := s.cfg.AD.TerminatedOU

			if err := s.adClient.MoveToOU(in.Username, targetOU); err != nil {
				return errResult(fmt.Sprintf("failed to move %q: %v", in.Username, err)), nil, nil
			}

			return okResult(fmt.Sprintf("Moved %q to %s", in.Username, targetOU)), nil, nil
		},
	)
}
