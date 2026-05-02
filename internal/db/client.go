package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	_ "github.com/microsoft/go-mssqldb"

	"github.com/jasondillingham/offboarding/internal/config"
)

// Client provides SQL Server database access.
type Client struct {
	cfg *config.DatabaseConfig
	db  *sql.DB
}

// New creates a new database client.
func New(cfg *config.DatabaseConfig) (*Client, error) {
	if cfg == nil {
		return nil, fmt.Errorf("database config is nil")
	}

	port := cfg.Port
	if port == 0 {
		port = 1433
	}

	connStr := fmt.Sprintf("server=%s;port=%d;database=%s;user id=%s;password=%s;encrypt=true;trustservercertificate=true",
		cfg.Server, port, cfg.Database, cfg.User, cfg.Password)

	db, err := sql.Open("sqlserver", connStr)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return &Client{cfg: cfg, db: db}, nil
}

// Close closes the database connection.
func (c *Client) Close() error {
	if c.db != nil {
		return c.db.Close()
	}
	return nil
}

// QueryResult contains the results of a SQL query.
type QueryResult struct {
	Columns  []string         `json:"columns"`
	Rows     []map[string]any `json:"rows"`
	RowCount int              `json:"row_count"`
}

// Query executes a SQL query and returns results.
func (c *Client) Query(ctx context.Context, query string, args ...any) (*QueryResult, error) {
	namedArgs := make([]any, len(args))
	for i, arg := range args {
		namedArgs[i] = sql.Named(fmt.Sprintf("p%d", i+1), arg)
	}

	rows, err := c.db.QueryContext(ctx, query, namedArgs...)
	if err != nil {
		return nil, fmt.Errorf("execute query: %w", err)
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("get columns: %w", err)
	}

	result := &QueryResult{
		Columns: columns,
		Rows:    []map[string]any{},
	}

	for rows.Next() {
		values := make([]any, len(columns))
		valuePtrs := make([]any, len(columns))
		for i := range values {
			valuePtrs[i] = &values[i]
		}

		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}

		row := make(map[string]any)
		for i, col := range columns {
			val := values[i]
			if b, ok := val.([]byte); ok {
				row[col] = string(b)
			} else {
				row[col] = val
			}
		}
		result.Rows = append(result.Rows, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rows: %w", err)
	}

	result.RowCount = len(result.Rows)
	return result, nil
}

// QueryJSON executes a SQL query and returns results as a JSON string.
func (c *Client) QueryJSON(ctx context.Context, query string, args ...any) (string, error) {
	result, err := c.Query(ctx, query, args...)
	if err != nil {
		return "", err
	}

	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal result: %w", err)
	}

	return string(data), nil
}

// Exec executes a SQL statement (UPDATE, INSERT, DELETE) and returns rows affected.
func (c *Client) Exec(ctx context.Context, query string, args ...any) (int64, error) {
	namedArgs := make([]any, len(args))
	for i, arg := range args {
		namedArgs[i] = sql.Named(fmt.Sprintf("p%d", i+1), arg)
	}

	result, err := c.db.ExecContext(ctx, query, namedArgs...)
	if err != nil {
		return 0, fmt.Errorf("execute statement: %w", err)
	}

	return result.RowsAffected()
}
