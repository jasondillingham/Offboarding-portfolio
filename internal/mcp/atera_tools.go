package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// document_offboarding — Add offboarding notes to an Atera ticket.
func (s *Server) registerDocumentOffboarding() {
	type Input struct {
		TicketID int    `json:"ticket_id" jsonschema:"Atera ticket ID to document the offboarding on"`
		Employee string `json:"employee" jsonschema:"Employee name being offboarded"`
		Notes    string `json:"notes" jsonschema:"Summary of offboarding steps completed"`
		Close    bool   `json:"close,omitempty" jsonschema:"Also close/resolve the ticket (default: false)"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "document_offboarding",
			Description: "Add an offboarding summary comment to an Atera ticket. Optionally closes the ticket. Use this as the final step to document what was done.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.TicketID == 0 {
				return errResult("ticket_id is required"), nil, nil
			}
			if in.Employee == "" {
				return errResult("employee is required"), nil, nil
			}
			if in.Notes == "" {
				return errResult("notes is required"), nil, nil
			}
			if s.ateraClient == nil {
				return errResult("Atera client not configured — check ../configs/atera_config.json"), nil, nil
			}

			var steps []string

			// Verify ticket exists
			ticket, err := s.ateraClient.GetTicket(in.TicketID)
			if err != nil {
				return errResult(fmt.Sprintf("could not find Atera ticket #%d: %v", in.TicketID, err)), nil, nil
			}
			steps = append(steps, fmt.Sprintf("OK: Found ticket #%d: %s (status: %s)", ticket.TicketID, ticket.TicketTitle, ticket.Status))

			// Add offboarding comment
			comment := fmt.Sprintf("=== OFFBOARDING: %s ===\n\n%s", in.Employee, in.Notes)
			if err := s.ateraClient.AddTicketComment(in.TicketID, comment); err != nil {
				return errResult(fmt.Sprintf("failed to add comment to ticket #%d: %v", in.TicketID, err)), nil, nil
			}
			steps = append(steps, fmt.Sprintf("OK: Added offboarding notes for %s", in.Employee))

			// Close ticket if requested
			if in.Close {
				if err := s.ateraClient.UpdateTicketStatus(in.TicketID, "Resolved"); err != nil {
					steps = append(steps, fmt.Sprintf("WARN: Could not close ticket: %v", err))
				} else {
					steps = append(steps, "OK: Ticket resolved/closed")
				}
			}

			return okResult(strings.Join(steps, "\n")), nil, nil
		},
	)
}
