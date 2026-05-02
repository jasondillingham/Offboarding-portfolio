package atera

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Config holds Atera API credentials.
type Config struct {
	API struct {
		BaseURL string `json:"baseUrl"`
	} `json:"api"`
	Authentication struct {
		APIKey string `json:"apiKey"`
	} `json:"authentication"`
}

// Ticket represents an Atera ticket.
type Ticket struct {
	TicketID    int    `json:"TicketID"`
	TicketTitle string `json:"TicketTitle"`
	Status      string `json:"TicketStatus"`
}

// Client provides Atera API access.
type Client struct {
	cfg        *Config
	httpClient *http.Client
}

// LoadConfig loads Atera credentials from atera_config.json.
func LoadConfig() (*Config, error) {
	candidates := []string{
		"../configs/atera_config.json",
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "configs", "atera_config.json"))
	}

	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		cfg := &Config{}
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse atera_config.json: %w", err)
		}
		return cfg, nil
	}

	return nil, fmt.Errorf("atera_config.json not found (tried %v)", candidates)
}

// New creates a new Atera API client.
func New(cfg *Config) *Client {
	return &Client{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// AddTicketComment adds a comment to an existing ticket.
func (c *Client) AddTicketComment(ticketID int, comment string) error {
	payload := map[string]any{
		"TicketID": ticketID,
		"Comment":  comment,
		"IsPublic": false,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal comment: %w", err)
	}

	_, err = c.post(fmt.Sprintf("/tickets/%d/comments", ticketID), body)
	return err
}

// UpdateTicketStatus updates a ticket's status.
func (c *Client) UpdateTicketStatus(ticketID int, status string) error {
	payload := map[string]any{
		"TicketStatus": status,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal update: %w", err)
	}

	_, err = c.post(fmt.Sprintf("/tickets/%d", ticketID), body)
	return err
}

// GetTicket retrieves a ticket by ID.
func (c *Client) GetTicket(ticketID int) (*Ticket, error) {
	body, err := c.get(fmt.Sprintf("/tickets/%d", ticketID))
	if err != nil {
		return nil, err
	}

	var ticket Ticket
	if err := json.Unmarshal(body, &ticket); err != nil {
		return nil, fmt.Errorf("parse ticket: %w", err)
	}

	return &ticket, nil
}

func (c *Client) get(path string) ([]byte, error) {
	url := c.cfg.API.BaseURL + path

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("X-API-KEY", c.cfg.Authentication.APIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(body))
	}

	return body, nil
}

func (c *Client) post(path string, payload []byte) ([]byte, error) {
	url := c.cfg.API.BaseURL + path

	req, err := http.NewRequest("POST", url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("X-API-KEY", c.cfg.Authentication.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(body))
	}

	return body, nil
}
