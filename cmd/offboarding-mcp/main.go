package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/jasondillingham/offboarding/internal/ad"
	"github.com/jasondillingham/offboarding/internal/atera"
	"github.com/jasondillingham/offboarding/internal/config"
	"github.com/jasondillingham/offboarding/internal/db"
	"github.com/jasondillingham/offboarding/internal/graph"
	"github.com/jasondillingham/offboarding/internal/mcp"
	"github.com/jasondillingham/offboarding/internal/truecontext"
)

var configPath = flag.String("config", "", "path to config file (default: auto-detect)")

func main() {
	flag.Parse()

	cfg, warnings, err := config.Load(*configPath)
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, w)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading config: %v\n", err)
		os.Exit(1)
	}

	opts := &mcp.ServerOptions{}

	// Database (required)
	dbClient, err := db.New(cfg.Database)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error connecting to database: %v\n", err)
		os.Exit(1)
	}
	defer dbClient.Close()
	opts.DBClient = dbClient

	// AD/LDAP (optional)
	if cfg.AD != nil && cfg.AD.Server != "" {
		adClient, err := ad.New(cfg.AD)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: AD connection failed: %v\n", err)
		} else {
			defer adClient.Close()
			opts.ADClient = adClient
		}
	}

	// Graph API (optional — prefers config.yaml credentials over shared msgraph_config.json)
	var graphOverride *graph.GraphOverride
	if cfg.Graph != nil {
		graphOverride = &graph.GraphOverride{
			TenantID:     cfg.Graph.TenantID,
			ClientID:     cfg.Graph.ClientID,
			ClientSecret: cfg.Graph.ClientSecret,
			Organization: cfg.Graph.Organization,
		}
	}
	graphCfg, err := graph.LoadConfig(graphOverride)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: Graph API not configured: %v\n", err)
	} else {
		opts.GraphClient = graph.New(graphCfg)
	}

	// TrueContext/ProntoForms (optional)
	tcCfg, err := truecontext.LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: TrueContext not configured: %v\n", err)
	} else {
		opts.TCClient = truecontext.New(tcCfg)
	}

	// Atera (optional)
	ateraCfg, err := atera.LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: Atera not configured: %v\n", err)
	} else {
		opts.AteraClient = atera.New(ateraCfg)
	}

	server := mcp.NewServer(cfg, opts)

	_ = server.Run(context.Background())
}
