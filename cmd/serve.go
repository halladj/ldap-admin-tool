package cmd

import (
	"fmt"
	"net"
	"strconv"

	"github.com/halladj/ldap-admin-tool/api"
	"github.com/halladj/ldap-admin-tool/internal/config"
	ldapclient "github.com/halladj/ldap-admin-tool/internal/ldap"
	"github.com/spf13/cobra"
)

var (
	servePort   int
	serveListen string
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the REST API server with Swagger UI",
	Long:  "Starts an HTTP server exposing all LDAP operations as a REST API. Swagger UI available at /swagger/index.html.",
	RunE:  runServe,
}

func init() {
	serveCmd.Flags().IntVarP(&servePort, "port", "p", 0, "Port to listen on (overrides the port of 'listen')")
	serveCmd.Flags().StringVar(&serveListen, "listen", "", "Address to listen on, host:port (default from config 'listen', 127.0.0.1:8080)")
	rootCmd.AddCommand(serveCmd)
}

func runServe(_ *cobra.Command, _ []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	adminPass, err := cfg.LoadAdminPassword()
	if err != nil {
		return err
	}

	if cfg.APIKey == "" {
		return fmt.Errorf("api_key is not set — run 'ldap-admin-tool generate-apikey' and add it to config.yaml or set LDAP_ADMIN_TOOL_API_KEY")
	}
	if len(cfg.APIKey) < 32 {
		return fmt.Errorf("api_key is too short (%d chars) — use 'ldap-admin-tool generate-apikey'", len(cfg.APIKey))
	}

	addr := cfg.Listen
	if serveListen != "" {
		addr = serveListen
	}
	if servePort != 0 {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return fmt.Errorf("invalid listen address %q: %w", addr, err)
		}
		addr = net.JoinHostPort(host, strconv.Itoa(servePort))
	}

	// Validate LDAP connectivity before starting the server
	client, err := ldapclient.NewClient(cfg, adminPass)
	if err != nil {
		return err
	}
	client.Close()

	return api.NewServer(cfg, adminPass).Start(addr)
}
