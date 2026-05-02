package mcp

import (
	"context"

	"github.com/jasondillingham/offboarding/internal/ad"
	"github.com/jasondillingham/offboarding/internal/atera"
	"github.com/jasondillingham/offboarding/internal/config"
	"github.com/jasondillingham/offboarding/internal/db"
	"github.com/jasondillingham/offboarding/internal/graph"
	"github.com/jasondillingham/offboarding/internal/truecontext"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server wraps an MCP server with offboarding tool integration.
type Server struct {
	mcpServer   *mcp.Server
	dbClient    *db.Client
	adClient    *ad.Client
	graphClient *graph.Client
	tcClient    *truecontext.Client
	ateraClient *atera.Client
	cfg         *config.Config
}

// ServerOptions holds optional clients that may not always be available.
type ServerOptions struct {
	DBClient    *db.Client
	ADClient    *ad.Client
	GraphClient *graph.Client
	TCClient    *truecontext.Client
	AteraClient *atera.Client
}

// NewServer creates a new offboarding MCP server with all tools registered.
func NewServer(cfg *config.Config, opts *ServerOptions) *Server {
	s := &Server{cfg: cfg}

	if opts != nil {
		s.dbClient = opts.DBClient
		s.adClient = opts.ADClient
		s.graphClient = opts.GraphClient
		s.tcClient = opts.TCClient
		s.ateraClient = opts.AteraClient
	}

	s.mcpServer = mcp.NewServer(
		&mcp.Implementation{
			Name:    "offboarding-mcp",
			Version: "0.1.0",
		},
		nil,
	)

	s.registerTools()
	return s
}

// Run starts the MCP server on stdio transport.
func (s *Server) Run(ctx context.Context) error {
	transport := &mcp.StdioTransport{}
	return s.mcpServer.Run(ctx, transport)
}

func (s *Server) registerTools() {
	// Step 1: Lock the user out
	s.registerDisableADAccount()
	// Step 2: Backup PC files
	s.registerBackupUserPC()
	// Step 3: Backup OneDrive
	s.registerBackupOneDrive()
	// Step 4: Convert mailbox to shared
	s.registerConvertMailbox()
	// Step 5: Remove M365 licenses
	s.registerRemoveM365Licenses()
	// Step 6: Check ERP dependencies
	s.registerCheckERPDependencies()
	// Step 7: Clear taker password
	s.registerClearTakerPassword()
	// Step 8: Disable ERP user
	s.registerDisableERPUser()
	// Step 9: Move to Terminated OU
	s.registerMoveToTerminatedOU()
	// Step 10: Check ProntoForms
	s.registerCheckProntoForms()
	// Step 11: Document in Atera
	s.registerDocumentOffboarding()
	// Step 12: Verify everything
	s.registerVerifyOffboarding()
}
