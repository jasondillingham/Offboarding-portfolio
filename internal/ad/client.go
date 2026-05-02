package ad

import (
	"crypto/tls"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/go-ldap/ldap/v3"
	"github.com/jasondillingham/offboarding/internal/config"
)

// Client provides LDAP operations against Active Directory.
type Client struct {
	cfg  *config.ADConfig
	conn *ldap.Conn
	mu   sync.Mutex
}

// New creates a new AD client and establishes an LDAP connection.
func New(cfg *config.ADConfig) (*Client, error) {
	c := &Client{cfg: cfg}
	if err := c.connect(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) connect() error {
	var url string
	if c.cfg.UseSSL {
		url = fmt.Sprintf("ldaps://%s:%d", c.cfg.Server, c.cfg.Port)
	} else {
		url = fmt.Sprintf("ldap://%s:%d", c.cfg.Server, c.cfg.Port)
	}

	conn, err := ldap.DialURL(url, ldap.DialWithTLSConfig(&tls.Config{
		InsecureSkipVerify: c.cfg.SkipTLSVerify,
	}))
	if err != nil {
		return fmt.Errorf("ldap connect to %s: %w", url, err)
	}

	if err := conn.Bind(c.cfg.BindDN, c.cfg.BindPassword); err != nil {
		conn.Close()
		return fmt.Errorf("ldap bind as %s: %w", c.cfg.BindDN, err)
	}

	c.conn = conn
	return nil
}

// ensureConn reconnects if the connection is stale.
func (c *Client) ensureConn() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		// Lightweight ping
		req := ldap.NewSearchRequest(
			c.cfg.BaseDN, ldap.ScopeBaseObject, ldap.NeverDerefAliases,
			0, 5, false, "(objectClass=*)", []string{"1.1"}, nil,
		)
		if _, err := c.conn.Search(req); err == nil {
			return nil
		}
		c.conn.Close()
	}

	return c.connect()
}

// Close closes the LDAP connection.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

// FindUser looks up a user by sAMAccountName and returns their DN and requested attributes.
func (c *Client) FindUser(username string, attrs []string) (*ldap.Entry, error) {
	if err := c.ensureConn(); err != nil {
		return nil, err
	}

	searchBase := c.cfg.UserSearchBase
	if searchBase == "" {
		searchBase = c.cfg.BaseDN
	}

	filter := fmt.Sprintf("(&(objectClass=user)(objectCategory=person)(sAMAccountName=%s))",
		ldap.EscapeFilter(username))

	req := ldap.NewSearchRequest(
		searchBase, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		1, 10, false, filter, attrs, nil,
	)

	result, err := c.conn.Search(req)
	if err != nil {
		return nil, fmt.Errorf("search for user %q: %w", username, err)
	}

	if len(result.Entries) == 0 {
		return nil, fmt.Errorf("user %q not found in AD", username)
	}

	return result.Entries[0], nil
}

// DisableUser disables an AD account by setting the ACCOUNTDISABLE bit in userAccountControl.
func (c *Client) DisableUser(username string) (string, error) {
	entry, err := c.FindUser(username, []string{"userAccountControl", "distinguishedName"})
	if err != nil {
		return "", err
	}

	uacStr := entry.GetAttributeValue("userAccountControl")
	uac, err := strconv.Atoi(uacStr)
	if err != nil {
		return "", fmt.Errorf("parse userAccountControl %q: %w", uacStr, err)
	}

	const accountDisable = 0x0002
	if uac&accountDisable != 0 {
		return entry.DN, fmt.Errorf("account %q is already disabled", username)
	}

	newUAC := uac | accountDisable

	modify := ldap.NewModifyRequest(entry.DN, nil)
	modify.Replace("userAccountControl", []string{strconv.Itoa(newUAC)})

	if err := c.conn.Modify(modify); err != nil {
		return entry.DN, fmt.Errorf("disable account: %w", err)
	}

	return entry.DN, nil
}

// SetDescription sets the description attribute on a user.
func (c *Client) SetDescription(username, description string) error {
	entry, err := c.FindUser(username, []string{"distinguishedName"})
	if err != nil {
		return err
	}

	modify := ldap.NewModifyRequest(entry.DN, nil)
	modify.Replace("description", []string{description})

	if err := c.conn.Modify(modify); err != nil {
		return fmt.Errorf("set description: %w", err)
	}

	return nil
}

// GetUserGroups returns all groups the user is a member of.
func (c *Client) GetUserGroups(username string) ([]string, error) {
	entry, err := c.FindUser(username, []string{"memberOf"})
	if err != nil {
		return nil, err
	}

	return entry.GetAttributeValues("memberOf"), nil
}

// RemoveFromGroup removes a user from a single group by modifying the group's member attribute.
func (c *Client) RemoveFromGroup(userDN, groupDN string) error {
	if err := c.ensureConn(); err != nil {
		return err
	}

	modify := ldap.NewModifyRequest(groupDN, nil)
	modify.Delete("member", []string{userDN})

	if err := c.conn.Modify(modify); err != nil {
		return fmt.Errorf("remove %q from group %q: %w", userDN, groupDN, err)
	}

	return nil
}

// RemoveFromAllGroups removes a user from every group they belong to.
// Returns the list of groups removed from and any errors.
func (c *Client) RemoveFromAllGroups(username string) (removed []string, errors []string, err error) {
	entry, err := c.FindUser(username, []string{"memberOf", "distinguishedName"})
	if err != nil {
		return nil, nil, err
	}

	groups := entry.GetAttributeValues("memberOf")
	for _, groupDN := range groups {
		if rmErr := c.RemoveFromGroup(entry.DN, groupDN); rmErr != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", groupDN, rmErr))
		} else {
			removed = append(removed, groupDN)
		}
	}

	return removed, errors, nil
}

// MoveToOU moves a user to a different OU using ModifyDN.
func (c *Client) MoveToOU(username, targetOU string) error {
	entry, err := c.FindUser(username, []string{"distinguishedName"})
	if err != nil {
		return err
	}

	if err := c.ensureConn(); err != nil {
		return err
	}

	// Extract the CN (first component of the DN)
	cn := extractCN(entry.DN)
	if cn == "" {
		return fmt.Errorf("could not extract CN from DN %q", entry.DN)
	}

	modDN := ldap.NewModifyDNRequest(entry.DN, cn, true, targetOU)
	if err := c.conn.ModifyDN(modDN); err != nil {
		return fmt.Errorf("move %q to %q: %w", entry.DN, targetOU, err)
	}

	return nil
}

// extractCN extracts the first RDN component (e.g. "CN=John Doe") from a DN.
func extractCN(dn string) string {
	parts := strings.SplitN(dn, ",", 2)
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}
