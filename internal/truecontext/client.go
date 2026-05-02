package truecontext

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Config holds TrueContext/ProntoForms API credentials.
type Config struct {
	API struct {
		BaseURL string `json:"baseUrl"`
	} `json:"api"`
	Authentication struct {
		APIKeyID     string `json:"apiKeyId"`
		APIKeySecret string `json:"apiKeySecret"`
	} `json:"authentication"`
}

// User represents a TrueContext team member.
type User struct {
	Identifier        string `json:"identifier"`
	Username          string `json:"username"`
	Role              string `json:"role"`
	Email             string `json:"email"`
	FirstName         string `json:"firstName"`
	LastName          string `json:"lastName"`
	LastLoginDate     string `json:"lastLoginDate"`
	LastReconcileDate string `json:"lastReconcileDate"`
}

// Client provides TrueContext API access.
type Client struct {
	cfg        *Config
	httpClient *http.Client
}

// LoadConfig loads TrueContext credentials from prontoforms_config.json.
func LoadConfig() (*Config, error) {
	candidates := []string{
		"../configs/prontoforms_config.json",
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "configs", "prontoforms_config.json"))
	}

	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		cfg := &Config{}
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse prontoforms_config.json: %w", err)
		}
		return cfg, nil
	}

	return nil, fmt.Errorf("prontoforms_config.json not found (tried %v)", candidates)
}

// New creates a new TrueContext API client.
func New(cfg *Config) *Client {
	return &Client{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// ListUsers returns all users, paginating through results.
func (c *Client) ListUsers() ([]User, error) {
	var allUsers []User
	page := 0
	pageSize := 100

	for {
		path := fmt.Sprintf("/users?p=%d&s=%d", page, pageSize)
		body, err := c.get(path)
		if err != nil {
			return nil, fmt.Errorf("list users page %d: %w", page, err)
		}

		var resp struct {
			TotalNumberOfResults int             `json:"totalNumberOfResults"`
			PageData             json.RawMessage `json:"pageData"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("parse users response: %w", err)
		}

		var users []User
		if err := json.Unmarshal(resp.PageData, &users); err != nil {
			return nil, fmt.Errorf("parse users page data: %w", err)
		}

		allUsers = append(allUsers, users...)

		if len(allUsers) >= resp.TotalNumberOfResults {
			break
		}
		page++
	}

	return allUsers, nil
}

// FindUser searches for a user by name or email (case-insensitive partial match).
func (c *Client) FindUser(search string) ([]User, error) {
	allUsers, err := c.ListUsers()
	if err != nil {
		return nil, err
	}

	search = toLower(search)
	var matches []User
	for _, u := range allUsers {
		if containsLower(u.Username, search) ||
			containsLower(u.Email, search) ||
			containsLower(u.FirstName+" "+u.LastName, search) {
			matches = append(matches, u)
		}
	}

	return matches, nil
}

func (c *Client) get(path string) ([]byte, error) {
	url := c.cfg.API.BaseURL + path

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.SetBasicAuth(c.cfg.Authentication.APIKeyID, c.cfg.Authentication.APIKeySecret)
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

func toLower(s string) string {
	b := make([]byte, len(s))
	for i := range s {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func containsLower(s, substr string) bool {
	s = toLower(s)
	return len(s) >= len(substr) && containsStr(s, substr)
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
