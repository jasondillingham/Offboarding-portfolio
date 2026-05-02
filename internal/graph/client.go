package graph

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config holds Microsoft Graph API credentials.
type Config struct {
	TenantID     string `json:"tenantId"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Organization string `json:"organization"` // Tenant domain (e.g. "example.com") for EXO PowerShell
}

// Client provides Microsoft Graph API and Exchange Online access.
type Client struct {
	cfg            *Config
	httpClient     *http.Client
	token          string
	tokenExpiry    time.Time
	exoToken       string
	exoTokenExpiry time.Time
	mu             sync.Mutex
}

// GraphOverride holds optional Graph credentials from the offboarding config.yaml.
// When provided, these take priority over the shared msgraph_config.json.
type GraphOverride struct {
	TenantID     string
	ClientID     string
	ClientSecret string
	Organization string
}

// LoadConfig loads Graph API credentials.
// If an override is provided with all required fields, it is used instead of msgraph_config.json.
func LoadConfig(override *GraphOverride) (*Config, error) {
	if override != nil && override.TenantID != "" && override.ClientID != "" && override.ClientSecret != "" {
		cfg := &Config{
			TenantID:     override.TenantID,
			ClientID:     override.ClientID,
			ClientSecret: override.ClientSecret,
			Organization: override.Organization,
		}
		if cfg.Organization == "" {
			cfg.Organization = cfg.TenantID
		}
		return cfg, nil
	}

	candidates := []string{
		"../configs/msgraph_config.json",
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "configs", "msgraph_config.json"))
	}

	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		cfg := &Config{}
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse msgraph_config.json: %w", err)
		}
		// Fallback: if organization not set, use tenantId (works but domain is preferred)
		if cfg.Organization == "" {
			cfg.Organization = cfg.TenantID
		}
		return cfg, nil
	}

	return nil, fmt.Errorf("msgraph_config.json not found (tried %v)", candidates)
}

// New creates a new Graph API client.
func New(cfg *Config) *Client {
	return &Client{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// getToken acquires or refreshes an OAuth2 token using client credentials.
func (c *Client) getToken() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.token != "" && time.Now().Before(c.tokenExpiry) {
		return c.token, nil
	}

	tokenURL := fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", c.cfg.TenantID)

	data := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.cfg.ClientID},
		"client_secret": {c.cfg.ClientSecret},
		"scope":         {"https://graph.microsoft.com/.default"},
	}

	resp, err := c.httpClient.Post(tokenURL, "application/x-www-form-urlencoded", strings.NewReader(data.Encode()))
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("token request failed (%d): %s", resp.StatusCode, string(body))
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return "", fmt.Errorf("parse token response: %w", err)
	}

	c.token = tokenResp.AccessToken
	c.tokenExpiry = time.Now().Add(time.Duration(tokenResp.ExpiresIn-300) * time.Second) // 5 min buffer

	return c.token, nil
}

// Get performs an authenticated GET request to the Graph API.
func (c *Client) Get(path string) ([]byte, error) {
	token, err := c.getToken()
	if err != nil {
		return nil, err
	}

	apiURL := "https://graph.microsoft.com/v1.0/" + path

	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("graph request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, parseGraphError(resp.StatusCode, body)
	}

	return body, nil
}

// GetJSON performs an authenticated GET and unmarshals the JSON response.
func (c *Client) GetJSON(path string, v any) error {
	data, err := c.Get(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// Patch performs an authenticated PATCH request to the Graph API.
func (c *Client) Patch(path string, body io.Reader) ([]byte, error) {
	token, err := c.getToken()
	if err != nil {
		return nil, err
	}

	apiURL := "https://graph.microsoft.com/v1.0/" + path

	req, err := http.NewRequest("PATCH", apiURL, body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("graph request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, parseGraphError(resp.StatusCode, respBody)
	}

	return respBody, nil
}

// getEXOToken acquires an access token for Exchange Online (different scope than Graph).
func (c *Client) getEXOToken() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.exoToken != "" && time.Now().Before(c.exoTokenExpiry) {
		return c.exoToken, nil
	}

	tokenURL := fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", c.cfg.TenantID)

	data := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.cfg.ClientID},
		"client_secret": {c.cfg.ClientSecret},
		"scope":         {"https://outlook.office365.com/.default"},
	}

	resp, err := c.httpClient.Post(tokenURL, "application/x-www-form-urlencoded", strings.NewReader(data.Encode()))
	if err != nil {
		return "", fmt.Errorf("EXO token request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("EXO token request failed (%d): %s", resp.StatusCode, string(body))
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return "", fmt.Errorf("parse EXO token response: %w", err)
	}

	c.exoToken = tokenResp.AccessToken
	c.exoTokenExpiry = time.Now().Add(time.Duration(tokenResp.ExpiresIn-300) * time.Second)

	return c.exoToken, nil
}

// RunEXO executes an Exchange Online PowerShell command using an app-only access token.
// Requires pwsh and ExchangeOnlineManagement module installed.
func (c *Client) RunEXO(commands ...string) (string, error) {
	token, err := c.getEXOToken()
	if err != nil {
		return "", fmt.Errorf("get EXO token: %w", err)
	}

	// Build a PowerShell script that connects with the token and runs the commands.
	// EXO v3.2+ requires AccessToken as SecureString, and Organization must be tenant domain.
	script := fmt.Sprintf(
		`$token = ConvertTo-SecureString -String '%s' -AsPlainText -Force; Connect-ExchangeOnline -AccessToken $token -Organization '%s' -ShowBanner:$false; %s; Disconnect-ExchangeOnline -Confirm:$false`,
		token, c.cfg.Organization, strings.Join(commands, "; "),
	)

	cmd := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", script)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("EXO command failed: %w\n%s", err, string(output))
	}

	return strings.TrimSpace(string(output)), nil
}

// Post performs an authenticated POST request to the Graph API.
func (c *Client) Post(path string, body io.Reader) ([]byte, error) {
	token, err := c.getToken()
	if err != nil {
		return nil, err
	}

	apiURL := "https://graph.microsoft.com/v1.0/" + path

	req, err := http.NewRequest("POST", apiURL, body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("graph request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, parseGraphError(resp.StatusCode, respBody)
	}

	return respBody, nil
}

// Delete performs an authenticated DELETE request to the Graph API.
func (c *Client) Delete(path string) ([]byte, error) {
	token, err := c.getToken()
	if err != nil {
		return nil, err
	}

	apiURL := "https://graph.microsoft.com/v1.0/" + path

	req, err := http.NewRequest("DELETE", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("graph request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, parseGraphError(resp.StatusCode, respBody)
	}

	return respBody, nil
}

// parseGraphError extracts code and message from a Graph API JSON error response.
func parseGraphError(statusCode int, body []byte) error {
	var graphErr struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &graphErr); err == nil && graphErr.Error.Code != "" {
		return fmt.Errorf("graph API error (%d): %s — %s", statusCode, graphErr.Error.Code, graphErr.Error.Message)
	}
	return fmt.Errorf("graph API error (%d): %s", statusCode, string(body))
}

// DownloadFile downloads a file from a URL (e.g. @microsoft.graph.downloadUrl) to a local path.
func (c *Client) DownloadFile(downloadURL, destPath string) (int64, error) {
	resp, err := c.httpClient.Get(downloadURL)
	if err != nil {
		return 0, fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("download failed (%d)", resp.StatusCode)
	}

	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, fmt.Errorf("create directory %s: %w", dir, err)
	}

	f, err := os.Create(destPath)
	if err != nil {
		return 0, fmt.Errorf("create file %s: %w", destPath, err)
	}
	defer f.Close()

	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return n, fmt.Errorf("write file: %w", err)
	}

	return n, nil
}
