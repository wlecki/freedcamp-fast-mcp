// Command freedcamp-mcp is an MCP server for Freedcamp over stdio.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	fc "github.com/wlecki/freedcamp-fast-mcp/internal/freedcamp"
	"github.com/wlecki/freedcamp-fast-mcp/internal/server"
)

// version is set by GoReleaser.
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	// stdout is the MCP channel, so logs go to stderr.
	log.SetOutput(os.Stderr)
	log.SetFlags(0)
	log.SetPrefix("freedcamp-mcp: ")

	// Credentials are loaded on the first tool call, so the server still
	// starts and lists its tools when they are missing. The error then
	// comes back from the tool call and tells the user what to set. Only a
	// working client is kept: after fixing the file, the next call retries.
	var (
		mu     sync.Mutex
		client server.API
	)
	load := func() (server.API, error) {
		creds, source, err := fc.LoadCredentials()
		if err != nil {
			return nil, err
		}
		c, err := fc.New(fc.Config{
			APIKey:    creds.APIKey,
			APISecret: creds.APISecret,
			BaseURL:   os.Getenv("FREEDCAMP_BASE_URL"),
			UserAgent: "freedcamp-mcp/" + version,
			TimeZone:  os.Getenv("FREEDCAMP_TIMEZONE"),
		})
		if err != nil {
			return nil, err
		}
		log.Printf("using credentials from %s", source)
		return c, nil
	}
	getAPI := func() (server.API, error) {
		mu.Lock()
		defer mu.Unlock()
		if client != nil {
			return client, nil
		}
		c, err := load()
		if err != nil {
			return nil, err
		}
		client = c
		return c, nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := server.Config{DefaultProject: strings.TrimSpace(os.Getenv("FREEDCAMP_DEFAULT_PROJECT"))}
	s := server.New(version, cfg, getAPI)
	if err := s.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
