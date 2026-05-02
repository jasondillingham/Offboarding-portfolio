package graph

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DriveItem represents a file or folder in OneDrive.
type DriveItem struct {
	ID                      string          `json:"id"`
	Name                    string          `json:"name"`
	Size                    int64           `json:"size"`
	Folder                  *FolderFacet    `json:"folder,omitempty"`
	DownloadURL             string          `json:"@microsoft.graph.downloadUrl,omitempty"`
}

// FolderFacet indicates an item is a folder.
type FolderFacet struct {
	ChildCount int `json:"childCount"`
}

// DriveItemsResponse is the Graph API response for listing drive items.
type DriveItemsResponse struct {
	Value    []DriveItem `json:"value"`
	NextLink string      `json:"@odata.nextLink,omitempty"`
}

// DriveInfo holds basic drive metadata.
type DriveInfo struct {
	ID    string `json:"id"`
	Owner struct {
		User struct {
			DisplayName string `json:"displayName"`
		} `json:"user"`
	} `json:"owner"`
	Quota struct {
		Used  int64 `json:"used"`
		Total int64 `json:"total"`
	} `json:"quota"`
}

// BackupResult tracks the outcome of an OneDrive backup.
type BackupResult struct {
	TotalFiles   int
	TotalFolders int
	TotalBytes   int64
	Errors       []string
}

// BackupOneDrive downloads all files from a user's OneDrive to destDir.
func (c *Client) BackupOneDrive(email, destDir string) (*BackupResult, error) {
	// Get the user's drive
	var drive DriveInfo
	if err := c.GetJSON(fmt.Sprintf("users/%s/drive", email), &drive); err != nil {
		return nil, fmt.Errorf("get drive for %s: %w", email, err)
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return nil, fmt.Errorf("create destination: %w", err)
	}

	result := &BackupResult{}
	c.downloadFolder(drive.ID, "root", destDir, result)

	return result, nil
}

// downloadFolder recursively downloads all items in a OneDrive folder.
func (c *Client) downloadFolder(driveID, folderID, destDir string, result *BackupResult) {
	// NOTE: do NOT use $select — Microsoft Graph strips @microsoft.graph.downloadUrl when $select is present
	path := fmt.Sprintf("drives/%s/items/%s/children", driveID, folderID)

	for path != "" {
		var resp DriveItemsResponse
		if err := c.GetJSON(path, &resp); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("list %s: %v", folderID, err))
			return
		}

		for _, item := range resp.Value {
			if item.Folder != nil {
				// Recurse into subfolder
				result.TotalFolders++
				subDir := filepath.Join(destDir, sanitizeFilename(item.Name))
				c.downloadFolder(driveID, item.ID, subDir, result)
			} else {
				// Download file
				destPath := filepath.Join(destDir, sanitizeFilename(item.Name))

				if item.DownloadURL == "" {
					// Fetch fresh download URL — no $select (it strips downloadUrl)
					var freshItem DriveItem
					if err := c.GetJSON(fmt.Sprintf("drives/%s/items/%s", driveID, item.ID), &freshItem); err != nil {
						result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", item.Name, err))
						continue
					}
					item.DownloadURL = freshItem.DownloadURL
				}

				if item.DownloadURL == "" {
					result.Errors = append(result.Errors, fmt.Sprintf("%s: no download URL available", item.Name))
					continue
				}

				n, err := c.DownloadFile(item.DownloadURL, destPath)
				if err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", item.Name, err))
					continue
				}

				result.TotalFiles++
				result.TotalBytes += n
			}
		}

		// Handle pagination
		if resp.NextLink != "" {
			// NextLink is a full URL — strip the base to get the relative path
			path = strings.TrimPrefix(resp.NextLink, "https://graph.microsoft.com/v1.0/")
		} else {
			path = ""
		}
	}
}

// sanitizeFilename removes characters that are problematic on filesystems.
func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
	)
	return replacer.Replace(name)
}
