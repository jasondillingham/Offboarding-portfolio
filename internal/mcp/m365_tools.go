package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// convert_mailbox — Convert a user's mailbox to shared, grant access, and set auto-reply.
func (s *Server) registerConvertMailbox() {
	type Input struct {
		Email     string `json:"email" jsonschema:"User's email address (UPN)"`
		GrantTo   string `json:"grant_to,omitempty" jsonschema:"Email to grant FullAccess on the shared mailbox (default: admin@example.com)"`
		AutoReply string `json:"auto_reply,omitempty" jsonschema:"Auto-reply message to set (e.g. 'No longer with company, contact X')"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "convert_mailbox",
			Description: "Convert a user's M365 mailbox to a shared mailbox, grant FullAccess, and optionally set an auto-reply. Uses Exchange Online PowerShell (via pwsh) for mailbox conversion and permissions, Graph API for auto-reply. MUST be done BEFORE moving the AD account to Terminated OU.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Email == "" {
				return errResult("email is required"), nil, nil
			}
			if s.graphClient == nil {
				return errResult("Graph API client not configured — check ../configs/msgraph_config.json"), nil, nil
			}

			grantTo := in.GrantTo
			if grantTo == "" {
				grantTo = "admin@example.com"
			}

			var steps []string

			// Step 1: Convert to shared mailbox via EXO PowerShell
			convertCmd := fmt.Sprintf("Set-Mailbox -Identity '%s' -Type Shared", in.Email)
			output, err := s.graphClient.RunEXO(convertCmd)
			if err != nil {
				steps = append(steps, fmt.Sprintf("FAIL: Convert mailbox: %v", err))
				return errResult(fmt.Sprintf("Failed to convert mailbox for %s:\n%s\n\nIs pwsh installed? brew install powershell\nIs ExchangeOnlineManagement installed? pwsh -Command \"Install-Module ExchangeOnlineManagement -Scope CurrentUser\"", in.Email, strings.Join(steps, "\n"))), nil, nil
			}
			steps = append(steps, fmt.Sprintf("OK: Converted %s to shared mailbox. %s", in.Email, output))

			// Step 2: Verify conversion
			verifyCmd := fmt.Sprintf("Get-Mailbox -Identity '%s' | Select-Object -ExpandProperty RecipientTypeDetails", in.Email)
			verifyOutput, err := s.graphClient.RunEXO(verifyCmd)
			if err != nil {
				steps = append(steps, fmt.Sprintf("WARN: Could not verify conversion: %v", err))
			} else {
				steps = append(steps, fmt.Sprintf("OK: Mailbox type is now: %s", verifyOutput))
			}

			// Step 3: Grant FullAccess
			grantCmd := fmt.Sprintf("Add-MailboxPermission -Identity '%s' -User '%s' -AccessRights FullAccess -AutoMapping $true", in.Email, grantTo)
			grantOutput, err := s.graphClient.RunEXO(grantCmd)
			if err != nil {
				steps = append(steps, fmt.Sprintf("WARN: Grant FullAccess failed: %v", err))
			} else {
				steps = append(steps, fmt.Sprintf("OK: Granted FullAccess to %s. %s", grantTo, grantOutput))
			}

			// Step 4: Set auto-reply via Graph API if requested
			if in.AutoReply != "" {
				autoReplyJSON := fmt.Sprintf(`{
					"automaticRepliesSetting": {
						"status": "alwaysEnabled",
						"internalReplyMessage": "%s",
						"externalReplyMessage": "%s"
					}
				}`, escapeJSON(in.AutoReply), escapeJSON(in.AutoReply))

				_, err := s.graphClient.Patch(
					fmt.Sprintf("users/%s/mailboxSettings", in.Email),
					strings.NewReader(autoReplyJSON),
				)
				if err != nil {
					steps = append(steps, fmt.Sprintf("WARN: Set auto-reply failed: %v", err))
				} else {
					steps = append(steps, fmt.Sprintf("OK: Auto-reply enabled: %s", in.AutoReply))
				}
			}

			return okResult(fmt.Sprintf("Mailbox conversion for %s:\n%s", in.Email, strings.Join(steps, "\n"))), nil, nil
		},
	)
}

// remove_m365_licenses — Block sign-in, remove groups, and revoke all licenses via Graph API.
func (s *Server) registerRemoveM365Licenses() {
	type Input struct {
		Email string `json:"email" jsonschema:"User's email address (UPN)"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "remove_m365_licenses",
			Description: "Block M365 sign-in, remove user from all M365/distribution groups, and revoke all licenses. Uses Graph API for sign-in and group removal, Exchange Online PowerShell for distribution list removal. Run AFTER converting mailbox to shared.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Email == "" {
				return errResult("email is required"), nil, nil
			}
			if s.graphClient == nil {
				return errResult("Graph API client not configured — check ../configs/msgraph_config.json"), nil, nil
			}

			var steps []string

			// Step 1: Block sign-in
			_, err := s.graphClient.Patch(
				fmt.Sprintf("users/%s", in.Email),
				strings.NewReader(`{"accountEnabled": false}`),
			)
			if err != nil {
				steps = append(steps, fmt.Sprintf("FAIL: Block sign-in: %v", err))
			} else {
				steps = append(steps, "OK: Sign-in blocked")
			}

			// Step 2: Get user ID and group memberships
			var userInfo struct {
				ID string `json:"id"`
			}
			if err := s.graphClient.GetJSON(fmt.Sprintf("users/%s?$select=id", in.Email), &userInfo); err != nil {
				steps = append(steps, fmt.Sprintf("FAIL: Could not get user ID: %v", err))
				return okResult(fmt.Sprintf("M365 cleanup for %s (partial):\n%s", in.Email, strings.Join(steps, "\n"))), nil, nil
			}

			var memberships struct {
				Value []struct {
					ID          string `json:"id"`
					DisplayName string `json:"displayName"`
					ODataType   string `json:"@odata.type"`
				} `json:"value"`
			}
			if err := s.graphClient.GetJSON(fmt.Sprintf("users/%s/memberOf?$select=id,displayName", in.Email), &memberships); err != nil {
				steps = append(steps, fmt.Sprintf("WARN: Could not list groups: %v", err))
			} else {
				// Filter to only actual groups — memberOf also returns directory roles
				// and admin units which can't be removed via the groups endpoint.
				removedCount := 0
				groupCount := 0
				for _, m := range memberships.Value {
					if m.ODataType != "#microsoft.graph.group" {
						continue
					}
					groupCount++
					_, err := s.graphClient.Delete(fmt.Sprintf("groups/%s/members/%s/$ref", m.ID, userInfo.ID))
					if err != nil {
						steps = append(steps, fmt.Sprintf("WARN: Remove from %q: %v", m.DisplayName, err))
					} else {
						removedCount++
					}
				}
				skipped := len(memberships.Value) - groupCount
				msg := fmt.Sprintf("OK: Removed from %d/%d groups", removedCount, groupCount)
				if skipped > 0 {
					msg += fmt.Sprintf(" (skipped %d directory roles/admin units)", skipped)
				}
				steps = append(steps, msg)
			}

			// Step 3: Remove distribution list memberships via EXO
			distListCmd := fmt.Sprintf("Get-DistributionGroup -ResultSize Unlimited | Where-Object { (Get-DistributionGroupMember $_.Identity | Where-Object {$_.PrimarySmtpAddress -eq '%s'}) } | Select-Object -ExpandProperty Identity", in.Email)
			distOutput, err := s.graphClient.RunEXO(distListCmd)
			if err != nil {
				steps = append(steps, fmt.Sprintf("WARN: Could not check distribution lists: %v", err))
			} else if distOutput != "" {
				distLists := strings.Split(strings.TrimSpace(distOutput), "\n")
				for _, dl := range distLists {
					dl = strings.TrimSpace(dl)
					if dl == "" {
						continue
					}
					removeCmd := fmt.Sprintf("Remove-DistributionGroupMember -Identity '%s' -Member '%s' -Confirm:$false", dl, in.Email)
					_, err := s.graphClient.RunEXO(removeCmd)
					if err != nil {
						steps = append(steps, fmt.Sprintf("WARN: Remove from dist list %q: %v", dl, err))
					} else {
						steps = append(steps, fmt.Sprintf("OK: Removed from distribution list %q", dl))
					}
				}
			} else {
				steps = append(steps, "OK: Not a member of any distribution lists")
			}

			// Step 4: Revoke all licenses
			var licenseInfo struct {
				Value []struct {
					SkuID string `json:"skuId"`
					SkuPN string `json:"skuPartNumber"`
				} `json:"value"`
			}
			if err := s.graphClient.GetJSON(fmt.Sprintf("users/%s/licenseDetails", in.Email), &licenseInfo); err != nil {
				steps = append(steps, fmt.Sprintf("WARN: Could not list licenses: %v", err))
			} else if len(licenseInfo.Value) > 0 {
				var skuIDs []string
				var skuNames []string
				for _, lic := range licenseInfo.Value {
					skuIDs = append(skuIDs, fmt.Sprintf("%q", lic.SkuID))
					skuNames = append(skuNames, lic.SkuPN)
				}

				removeBody := fmt.Sprintf(`{"addLicenses":[],"removeLicenses":[%s]}`, strings.Join(skuIDs, ","))
				_, err := s.graphClient.Post(
					fmt.Sprintf("users/%s/assignLicense", in.Email),
					strings.NewReader(removeBody),
				)
				if err != nil {
					steps = append(steps, fmt.Sprintf("FAIL: Revoke licenses: %v", err))
				} else {
					steps = append(steps, fmt.Sprintf("OK: Revoked %d licenses: %s", len(skuIDs), strings.Join(skuNames, ", ")))
				}
			} else {
				steps = append(steps, "OK: No licenses to revoke")
			}

			return okResult(fmt.Sprintf("M365 cleanup for %s:\n%s", in.Email, strings.Join(steps, "\n"))), nil, nil
		},
	)
}

// escapeJSON escapes a string for embedding in a JSON string literal.
func escapeJSON(s string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"\n", `\n`,
		"\r", `\r`,
		"\t", `\t`,
	)
	return replacer.Replace(s)
}
