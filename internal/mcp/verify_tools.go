package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// verify_offboarding — Check all systems to confirm offboarding is complete.
func (s *Server) registerVerifyOffboarding() {
	type Input struct {
		Username string `json:"username" jsonschema:"AD sAMAccountName"`
		Email    string `json:"email,omitempty" jsonschema:"M365 email/UPN (if different from username@example.com)"`
		ERPUser  string `json:"erp_user,omitempty" jsonschema:"ERP user ID (if different from AD username)"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "verify_offboarding",
			Description: "Verify that offboarding is complete by checking AD, M365, and ERP status in one shot. Reports pass/fail for each system: AD disabled, M365 sign-in blocked, M365 licenses removed, M365 groups removed, ERP soft-deleted.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Username == "" {
				return errResult("username is required"), nil, nil
			}

			email := in.Email
			if email == "" {
				email = in.Username + "@example.com"
			}
			erpUser := in.ERPUser
			if erpUser == "" {
				erpUser = in.Username
			}

			type checkItem struct {
				System string
				Check  string
				Status string // PASS, FAIL, WARN, SKIP
				Detail string
			}

			var checks []checkItem

			// === AD Checks ===
			if s.adClient != nil {
				entry, err := s.adClient.FindUser(in.Username, []string{"userAccountControl", "memberOf", "distinguishedName"})
				if err != nil {
					checks = append(checks, checkItem{"AD", "Account exists", "SKIP", fmt.Sprintf("User not found: %v", err)})
				} else {
					// Check disabled
					uacStr := entry.GetAttributeValue("userAccountControl")
					var uac int
					fmt.Sscanf(uacStr, "%d", &uac)
					if uac&0x0002 != 0 {
						checks = append(checks, checkItem{"AD", "Account disabled", "PASS", ""})
					} else {
						checks = append(checks, checkItem{"AD", "Account disabled", "FAIL", fmt.Sprintf("userAccountControl=%d (ACCOUNTDISABLE bit not set)", uac)})
					}

					// Check groups removed
					groups := entry.GetAttributeValues("memberOf")
					if len(groups) == 0 {
						checks = append(checks, checkItem{"AD", "Groups removed", "PASS", ""})
					} else {
						checks = append(checks, checkItem{"AD", "Groups removed", "FAIL", fmt.Sprintf("Still in %d groups", len(groups))})
					}

					// Check OU
					dn := entry.DN
					terminatedOU := strings.ToLower(s.cfg.AD.TerminatedOU)
					if strings.Contains(strings.ToLower(dn), terminatedOU) {
						checks = append(checks, checkItem{"AD", "Moved to Terminated OU", "PASS", ""})
					} else {
						checks = append(checks, checkItem{"AD", "Moved to Terminated OU", "FAIL", fmt.Sprintf("Current DN: %s", dn)})
					}
				}
			} else {
				checks = append(checks, checkItem{"AD", "All checks", "SKIP", "AD client not configured"})
			}

			// === M365 Checks ===
			if s.graphClient != nil {
				// Check sign-in blocked
				var userInfo struct {
					AccountEnabled bool   `json:"accountEnabled"`
					ID             string `json:"id"`
				}
				if err := s.graphClient.GetJSON(fmt.Sprintf("users/%s?$select=accountEnabled,id", email), &userInfo); err != nil {
					checks = append(checks, checkItem{"M365", "Account exists", "SKIP", fmt.Sprintf("User not found: %v", err)})
				} else {
					if !userInfo.AccountEnabled {
						checks = append(checks, checkItem{"M365", "Sign-in blocked", "PASS", ""})
					} else {
						checks = append(checks, checkItem{"M365", "Sign-in blocked", "FAIL", "accountEnabled is still true"})
					}

					// Check licenses
					var licenseInfo struct {
						Value []struct {
							SkuPN string `json:"skuPartNumber"`
						} `json:"value"`
					}
					if err := s.graphClient.GetJSON(fmt.Sprintf("users/%s/licenseDetails", email), &licenseInfo); err != nil {
						checks = append(checks, checkItem{"M365", "Licenses removed", "WARN", fmt.Sprintf("Could not check: %v", err)})
					} else if len(licenseInfo.Value) == 0 {
						checks = append(checks, checkItem{"M365", "Licenses removed", "PASS", ""})
					} else {
						var names []string
						for _, l := range licenseInfo.Value {
							names = append(names, l.SkuPN)
						}
						checks = append(checks, checkItem{"M365", "Licenses removed", "FAIL", fmt.Sprintf("Still has %d licenses: %s", len(names), strings.Join(names, ", "))})
					}

					// Check group memberships
					var groups struct {
						Value []struct {
							DisplayName string `json:"displayName"`
						} `json:"value"`
					}
					if err := s.graphClient.GetJSON(fmt.Sprintf("users/%s/memberOf?$select=displayName", email), &groups); err != nil {
						checks = append(checks, checkItem{"M365", "Groups removed", "WARN", fmt.Sprintf("Could not check: %v", err)})
					} else if len(groups.Value) == 0 {
						checks = append(checks, checkItem{"M365", "Groups removed", "PASS", ""})
					} else {
						var names []string
						for _, g := range groups.Value {
							names = append(names, g.DisplayName)
						}
						checks = append(checks, checkItem{"M365", "Groups removed", "FAIL", fmt.Sprintf("Still in %d groups: %s", len(names), strings.Join(names, ", "))})
					}
				}
			} else {
				checks = append(checks, checkItem{"M365", "All checks", "SKIP", "Graph client not configured"})
			}

			// === ERP Checks ===
			if s.dbClient != nil {
				statusQuery := `SELECT id, delete_flag, active, password FROM users WITH (NOLOCK) WHERE id = @p1`
				result, err := s.dbClient.Query(ctx, statusQuery, erpUser)
				if err != nil {
					checks = append(checks, checkItem{"ERP", "User lookup", "WARN", fmt.Sprintf("Query failed: %v", err)})
				} else if result.RowCount == 0 {
					checks = append(checks, checkItem{"ERP", "User exists", "SKIP", "No ERP account found"})
				} else {
					row := result.Rows[0]
					deleteFlag, _ := row["delete_flag"].(string)
					active, _ := row["active"].(string)
					password := row["password"]

					if strings.EqualFold(deleteFlag, "Y") && strings.EqualFold(active, "N") {
						checks = append(checks, checkItem{"ERP", "Soft-deleted", "PASS", ""})
					} else {
						checks = append(checks, checkItem{"ERP", "Soft-deleted", "FAIL", fmt.Sprintf("delete_flag=%s, active=%s", deleteFlag, active)})
					}

					if password == nil || password == "" {
						checks = append(checks, checkItem{"ERP", "Taker password cleared", "PASS", ""})
					} else {
						checks = append(checks, checkItem{"ERP", "Taker password cleared", "FAIL", "Password is still set"})
					}
				}
			} else {
				checks = append(checks, checkItem{"ERP", "All checks", "SKIP", "Database not configured"})
			}

			// === ProntoForms Check ===
			if s.tcClient != nil {
				matches, err := s.tcClient.FindUser(in.Username)
				if err != nil {
					checks = append(checks, checkItem{"ProntoForms", "Account check", "WARN", fmt.Sprintf("Search failed: %v", err)})
				} else if len(matches) == 0 {
					checks = append(checks, checkItem{"ProntoForms", "No account", "PASS", ""})
				} else {
					var names []string
					for _, u := range matches {
						names = append(names, fmt.Sprintf("%s %s (%s)", u.FirstName, u.LastName, u.Username))
					}
					checks = append(checks, checkItem{"ProntoForms", "Account deactivated", "WARN", fmt.Sprintf("Found %d account(s): %s — verify manually", len(matches), strings.Join(names, ", "))})
				}
			}

			// Build output
			passCount := 0
			failCount := 0
			warnCount := 0
			skipCount := 0

			var lines []string
			lines = append(lines, fmt.Sprintf("OFFBOARDING VERIFICATION: %s (%s)", in.Username, email))
			lines = append(lines, strings.Repeat("=", 60))

			for _, c := range checks {
				var icon string
				switch c.Status {
				case "PASS":
					icon = "PASS"
					passCount++
				case "FAIL":
					icon = "FAIL"
					failCount++
				case "WARN":
					icon = "WARN"
					warnCount++
				case "SKIP":
					icon = "SKIP"
					skipCount++
				}

				line := fmt.Sprintf("[%s] %s: %s", icon, c.System, c.Check)
				if c.Detail != "" {
					line += " — " + c.Detail
				}
				lines = append(lines, line)
			}

			lines = append(lines, strings.Repeat("=", 60))
			lines = append(lines, fmt.Sprintf("Results: %d PASS, %d FAIL, %d WARN, %d SKIP", passCount, failCount, warnCount, skipCount))

			if failCount == 0 && warnCount == 0 {
				lines = append(lines, "Offboarding is COMPLETE.")
			} else if failCount > 0 {
				lines = append(lines, "Offboarding is INCOMPLETE — see FAIL items above.")
			} else {
				lines = append(lines, "Offboarding may be complete — review WARN items above.")
			}

			return okResult(strings.Join(lines, "\n")), nil, nil
		},
	)
}
