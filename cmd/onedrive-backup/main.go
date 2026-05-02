package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/jasondillingham/offboarding/internal/graph"
)

func main() {
	email := flag.String("email", "", "user email")
	dest := flag.String("dest", "", "destination directory")
	flag.Parse()
	if *email == "" || *dest == "" {
		fmt.Fprintln(os.Stderr, "usage: onedrive-backup -email <user> -dest <dir>")
		os.Exit(2)
	}
	cfg, err := graph.LoadConfig(nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Graph config: %v\n", err)
		os.Exit(1)
	}
	c := graph.New(cfg)
	res, err := c.BackupOneDrive(*email, *dest)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Backup error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Files: %d, Folders: %d, Bytes: %d, Errors: %d\n", res.TotalFiles, res.TotalFolders, res.TotalBytes, len(res.Errors))
	for i, e := range res.Errors {
		if i < 30 {
			fmt.Printf("  ERR: %s\n", e)
		}
	}
}
