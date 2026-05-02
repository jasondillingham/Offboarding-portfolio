package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// check_erp_dependencies — Check if a ERP user has open orders, POs, quotes, RMAs, etc.
func (s *Server) registerCheckERPDependencies() {
	type Input struct {
		UserID string `json:"user_id" jsonschema:"ERP user ID (the 'id' column in the users table)"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "check_erp_dependencies",
			Description: "Check if a ERP user account can safely be soft-deleted. Checks for open orders (as taker), open POs, items where they are default buyer, customers where they are default salesrep, open transfers, and open quotes/RMAs. Returns a summary of blockers.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.UserID == "" {
				return errResult("user_id is required"), nil, nil
			}

			type check struct {
				Name  string
				Query string
			}

			checks := []check{
				{
					Name: "Open orders as taker",
					Query: `SELECT order_no, customer_id, order_date
						FROM oe_hdr WITH (NOLOCK)
						WHERE taker = @p1 AND projected_order = 'N' AND rma_flag = 'N'
						AND completed = 'N' AND cancel_flag = 'N' AND delete_flag = 'N'`,
				},
				{
					Name: "Open quotes/projected orders as taker",
					Query: `SELECT order_no, customer_id, order_date
						FROM oe_hdr WITH (NOLOCK)
						WHERE taker = @p1 AND projected_order = 'Y'
						AND completed = 'N' AND cancel_flag = 'N' AND delete_flag = 'N'`,
				},
				{
					Name: "Open RMAs as taker",
					Query: `SELECT order_no, customer_id, order_date
						FROM oe_hdr WITH (NOLOCK)
						WHERE taker = @p1 AND rma_flag = 'Y'
						AND completed = 'N' AND cancel_flag = 'N' AND delete_flag = 'N'`,
				},
				{
					Name: "Open POs as creator",
					Query: `SELECT po_no, created_by
						FROM po_hdr WITH (NOLOCK)
						WHERE created_by = @p1 AND complete = 'N'`,
				},
				{
					Name: "Default buyer on items",
					Query: `SELECT item_id, buyer_id
						FROM inv_mast WITH (NOLOCK)
						WHERE buyer_id = @p1`,
				},
				{
					Name: "Default salesrep on customers",
					Query: `SELECT customer_id, salesrep_id
						FROM customer WITH (NOLOCK)
						WHERE salesrep_id = @p1`,
				},
				{
					Name: "Open transfers",
					Query: `SELECT transfer_no, created_by
						FROM transfer_hdr WITH (NOLOCK)
						WHERE created_by = @p1 AND complete_flag = 'N'`,
				},
			}

			type checkResult struct {
				Name     string           `json:"name"`
				Count    int              `json:"count"`
				Rows     []map[string]any `json:"rows,omitempty"`
				Blocking bool             `json:"blocking"`
				Error    string           `json:"error,omitempty"`
			}

			var results []checkResult
			var warnings []string
			hasBlockers := false

			for _, c := range checks {
				qr, err := s.dbClient.Query(ctx, c.Query, in.UserID)
				if err != nil {
					results = append(results, checkResult{
						Name:  c.Name,
						Count: -1,
						Error: err.Error(),
					})
					warnings = append(warnings, fmt.Sprintf("WARN: %s query failed: %v", c.Name, err))
					continue
				}

				blocking := qr.RowCount > 0
				if blocking {
					hasBlockers = true
				}

				cr := checkResult{
					Name:     c.Name,
					Count:    qr.RowCount,
					Blocking: blocking,
				}
				// Include row details for blocking items (limit to 20)
				if blocking && qr.RowCount <= 20 {
					cr.Rows = qr.Rows
				}
				results = append(results, cr)
			}

			// Check current user status
			statusQuery := `SELECT id, delete_flag, active, password
				FROM users WITH (NOLOCK)
				WHERE id = @p1`
			userResult, err := s.dbClient.Query(ctx, statusQuery, in.UserID)
			if err != nil {
				return errResult(fmt.Sprintf("could not look up ERP user %q: %v", in.UserID, err)), nil, nil
			}

			summary := struct {
				UserID      string        `json:"user_id"`
				UserFound   bool          `json:"user_found"`
				CanDelete   bool          `json:"can_delete"`
				Blockers    []checkResult `json:"checks"`
				UserStatus  []map[string]any `json:"user_status,omitempty"`
			}{
				UserID:    in.UserID,
				UserFound: userResult.RowCount > 0,
				CanDelete: !hasBlockers,
				Blockers:  results,
			}
			if userResult.RowCount > 0 {
				summary.UserStatus = userResult.Rows
			}

			data, _ := json.MarshalIndent(summary, "", "  ")

			var msg string
			if hasBlockers {
				var blockerNames []string
				for _, r := range results {
					if r.Blocking {
						blockerNames = append(blockerNames, fmt.Sprintf("%s (%d)", r.Name, r.Count))
					}
				}
				msg = fmt.Sprintf("CANNOT delete ERP user %q — blockers found: %s\n\n%s",
					in.UserID, strings.Join(blockerNames, ", "), string(data))
			} else {
				msg = fmt.Sprintf("ERP user %q CAN be safely deleted (no blockers found).\n\n%s",
					in.UserID, string(data))
			}

			if len(warnings) > 0 {
				msg += "\n\n" + strings.Join(warnings, "\n")
			}

			return okResult(msg), nil, nil
		},
	)
}

// clear_taker_password — Clear the taker password in the ERP to free it for reuse.
func (s *Server) registerClearTakerPassword() {
	type Input struct {
		UserID string `json:"user_id" jsonschema:"ERP user ID"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "clear_taker_password",
			Description: "Clear a ERP user's taker password (the 'password' column in the users table). This frees the password for reuse by another employee.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.UserID == "" {
				return errResult("user_id is required"), nil, nil
			}

			// Verify user exists and check current password
			existsQuery := `SELECT id, password FROM users WITH (NOLOCK) WHERE id = @p1`
			result, err := s.dbClient.Query(ctx, existsQuery, in.UserID)
			if err != nil {
				return errResult(fmt.Sprintf("could not look up user: %v", err)), nil, nil
			}
			if result.RowCount == 0 {
				return errResult(fmt.Sprintf("ERP user %q not found", in.UserID)), nil, nil
			}

			// Check if password is already null
			currentPwd := result.Rows[0]["password"]
			if currentPwd == nil || currentPwd == "" {
				return okResult(fmt.Sprintf("ERP user %q already has no taker password set — nothing to clear.", in.UserID)), nil, nil
			}

			// Clear the password
			rows, err := s.dbClient.Exec(ctx, `UPDATE users SET password = NULL WHERE id = @p1`, in.UserID)
			if err != nil {
				return errResult(fmt.Sprintf("failed to clear taker password: %v", err)), nil, nil
			}

			return okResult(fmt.Sprintf("Cleared taker password %q for ERP user %q (%d row affected).", currentPwd, in.UserID, rows)), nil, nil
		},
	)
}

// disable_erp_user — Soft-delete a ERP user by setting delete_flag='Y' and active='N'.
func (s *Server) registerDisableERPUser() {
	type Input struct {
		UserID string `json:"user_id" jsonschema:"ERP user ID"`
		Force  bool   `json:"force,omitempty" jsonschema:"Skip dependency check (dangerous — only use if you already verified)"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "disable_erp_user",
			Description: "Soft-delete a ERP user by setting delete_flag='Y' and active='N'. By default, runs check_erp_dependencies first and refuses if blockers exist. Use force=true only if you already verified dependencies.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.UserID == "" {
				return errResult("user_id is required"), nil, nil
			}

			// Check if already soft-deleted
			statusQuery := `SELECT id, delete_flag, active FROM users WITH (NOLOCK) WHERE id = @p1`
			statusResult, err := s.dbClient.Query(ctx, statusQuery, in.UserID)
			if err != nil {
				return errResult(fmt.Sprintf("could not look up user: %v", err)), nil, nil
			}
			if statusResult.RowCount == 0 {
				return errResult(fmt.Sprintf("ERP user %q not found", in.UserID)), nil, nil
			}
			deleteFlag, _ := statusResult.Rows[0]["delete_flag"].(string)
			active, _ := statusResult.Rows[0]["active"].(string)
			if strings.EqualFold(deleteFlag, "Y") && strings.EqualFold(active, "N") {
				return okResult(fmt.Sprintf("SKIP: ERP user %q is already soft-deleted (delete_flag=Y, active=N).", in.UserID)), nil, nil
			}

			if !in.Force {
				// Run dependency check
				checks := []struct {
					name  string
					query string
				}{
					{"open orders", `SELECT COUNT(*) as cnt FROM oe_hdr WITH (NOLOCK) WHERE taker = @p1 AND projected_order = 'N' AND rma_flag = 'N' AND completed = 'N' AND cancel_flag = 'N' AND delete_flag = 'N'`},
					{"open quotes", `SELECT COUNT(*) as cnt FROM oe_hdr WITH (NOLOCK) WHERE taker = @p1 AND projected_order = 'Y' AND completed = 'N' AND cancel_flag = 'N' AND delete_flag = 'N'`},
					{"open RMAs", `SELECT COUNT(*) as cnt FROM oe_hdr WITH (NOLOCK) WHERE taker = @p1 AND rma_flag = 'Y' AND completed = 'N' AND cancel_flag = 'N' AND delete_flag = 'N'`},
					{"open POs", `SELECT COUNT(*) as cnt FROM po_hdr WITH (NOLOCK) WHERE created_by = @p1 AND complete = 'N'`},
					{"buyer assignments", `SELECT COUNT(*) as cnt FROM inv_mast WITH (NOLOCK) WHERE buyer_id = @p1`},
					{"salesrep assignments", `SELECT COUNT(*) as cnt FROM customer WITH (NOLOCK) WHERE salesrep_id = @p1`},
					{"open transfers", `SELECT COUNT(*) as cnt FROM transfer_hdr WITH (NOLOCK) WHERE created_by = @p1 AND complete_flag = 'N'`},
				}

				var blockers []string
				for _, c := range checks {
					result, err := s.dbClient.Query(ctx, c.query, in.UserID)
					if err != nil {
						continue
					}
					if result.RowCount > 0 {
						if cnt, ok := result.Rows[0]["cnt"]; ok {
							if n, ok := cnt.(int64); ok && n > 0 {
								blockers = append(blockers, fmt.Sprintf("%s: %d", c.name, n))
							}
						}
					}
				}

				if len(blockers) > 0 {
					return errResult(fmt.Sprintf("Cannot delete ERP user %q — blockers: %s\nUse check_erp_dependencies for details, or force=true to override.",
						in.UserID, strings.Join(blockers, ", "))), nil, nil
				}
			}

			rows, err := s.dbClient.Exec(ctx,
				`UPDATE users SET delete_flag = 'Y', active = 'N' WHERE id = @p1`, in.UserID)
			if err != nil {
				return errResult(fmt.Sprintf("failed to disable ERP user: %v", err)), nil, nil
			}
			if rows == 0 {
				return errResult(fmt.Sprintf("ERP user %q not found", in.UserID)), nil, nil
			}

			return okResult(fmt.Sprintf("ERP user %q has been soft-deleted (delete_flag=Y, active=N).", in.UserID)), nil, nil
		},
	)
}
