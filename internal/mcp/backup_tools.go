package mcp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// backup_user_pc — SSH to a Windows machine and copy user profile files to Synology.
func (s *Server) registerBackupUserPC() {
	type Input struct {
		Username  string `json:"username" jsonschema:"Windows username (profile folder name)"`
		MachineIP string `json:"machine_ip" jsonschema:"IP address of the Windows machine"`
		SSHUser   string `json:"ssh_user,omitempty" jsonschema:"SSH user for the Windows machine (overrides config default)"`
		Password  string `json:"password,omitempty" jsonschema:"SSH password (overrides config default)"`
		Folders   string `json:"folders,omitempty" jsonschema:"Comma-separated folders to backup (default: Desktop,Documents,Downloads)"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "backup_user_pc",
			Description: "Backup a user's Desktop, Documents, and Downloads from their Windows PC via SSH (sshpass + scp). Files are copied to the Synology offboarding archive. The Synology share must be mounted. SSH credentials come from config or can be overridden per-call.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Username == "" {
				return errResult("username is required"), nil, nil
			}
			if in.MachineIP == "" {
				return errResult("machine_ip is required"), nil, nil
			}

			// Resolve SSH credentials: per-call overrides config
			sshUser := in.SSHUser
			if sshUser == "" {
				sshUser = s.cfg.SSH.User
			}
			sshPassword := in.Password
			if sshPassword == "" {
				sshPassword = s.cfg.SSH.Password
			}
			if sshPassword == "" {
				return errResult("ssh password is required — set it in config.yaml under ssh.password or pass it as the password parameter"), nil, nil
			}

			// Verify sshpass is installed
			if _, err := exec.LookPath("sshpass"); err != nil {
				return errResult("sshpass is not installed — install it with: brew install sshpass"), nil, nil
			}

			folders := []string{"Desktop", "Documents", "Downloads"}
			if in.Folders != "" {
				folders = strings.Split(in.Folders, ",")
				for i := range folders {
					folders[i] = strings.TrimSpace(folders[i])
				}
			}

			// Create destination directory
			dateStr := time.Now().Format("2006-01-02")
			destBase := filepath.Join(s.cfg.Synology.MountPath, fmt.Sprintf("%s_%s", in.Username, dateStr))

			// Verify Synology is mounted
			if _, err := os.Stat(s.cfg.Synology.MountPath); err != nil {
				return errResult(fmt.Sprintf("Synology not mounted at %s — mount it first: open smb://offboard-svc@synology2/offboarding-archive", s.cfg.Synology.MountPath)), nil, nil
			}

			var results []string
			for _, folder := range folders {
				destDir := filepath.Join(destBase, strings.ToLower(folder))
				if err := os.MkdirAll(destDir, 0755); err != nil {
					results = append(results, fmt.Sprintf("FAIL %s: could not create %s: %v", folder, destDir, err))
					continue
				}

				src := fmt.Sprintf("%s@%s:C:/Users/%s/%s/*", sshUser, in.MachineIP, in.Username, folder)
				cmd := exec.CommandContext(ctx, "sshpass", "-p", sshPassword,
					"scp", "-r", "-o", "StrictHostKeyChecking=no", src, destDir+"/")
				output, err := cmd.CombinedOutput()
				if err != nil {
					results = append(results, fmt.Sprintf("FAIL %s: %v\n%s", folder, err, string(output)))
				} else {
					results = append(results, fmt.Sprintf("OK %s → %s", folder, destDir))
				}
			}

			return okResult(fmt.Sprintf("PC backup for %s:\n%s", in.Username, strings.Join(results, "\n"))), nil, nil
		},
	)
}

// backup_onedrive — Download all of a user's OneDrive files to Synology via Graph API.
func (s *Server) registerBackupOneDrive() {
	type Input struct {
		Email string `json:"email" jsonschema:"User's email address (UPN) to backup OneDrive from"`
	}

	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "backup_onedrive",
			Description: "Backup a user's entire OneDrive to the Synology offboarding archive. Authenticates via Graph API (client credentials from msgraph_config.json), recursively downloads all files and folders. The Synology share must be mounted.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Email == "" {
				return errResult("email is required"), nil, nil
			}
			if s.graphClient == nil {
				return errResult("Graph API client not configured — check ../configs/msgraph_config.json"), nil, nil
			}

			// Verify Synology is mounted
			if _, err := os.Stat(s.cfg.Synology.MountPath); err != nil {
				return errResult(fmt.Sprintf("Synology not mounted at %s — mount it first: open smb://offboard-svc@synology2/offboarding-archive", s.cfg.Synology.MountPath)), nil, nil
			}

			// Build destination path
			username := strings.Split(in.Email, "@")[0]
			dateStr := time.Now().Format("2006-01-02")
			destDir := filepath.Join(s.cfg.Synology.MountPath, fmt.Sprintf("%s_%s", username, dateStr), "onedrive")

			// Download everything
			result, err := s.graphClient.BackupOneDrive(in.Email, destDir)
			if err != nil {
				return errResult(fmt.Sprintf("OneDrive backup failed for %s: %v", in.Email, err)), nil, nil
			}

			// Build summary
			summary := fmt.Sprintf("OneDrive backup complete for %s\n"+
				"Destination: %s\n"+
				"Files: %d\n"+
				"Folders: %d\n"+
				"Total size: %s",
				in.Email, destDir, result.TotalFiles, result.TotalFolders, formatBytes(result.TotalBytes))

			if len(result.Errors) > 0 {
				summary += fmt.Sprintf("\n\nErrors (%d):\n", len(result.Errors))
				for _, e := range result.Errors {
					summary += fmt.Sprintf("  - %s\n", e)
				}
			}

			return okResult(summary), nil, nil
		},
	)
}

func formatBytes(b int64) string {
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d bytes", b)
	}
}
