package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func (c *CLI) addInstallCmd() {
	installCmd := harness.GetInstallCmd(func() harness.Writer { return c.writer })
	installCmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Lookup("local").Value.String() != "" {
			return nil
		}
		if len(args) == 0 {
			if cmd.Flags().Lookup("from-config").Value.String() != "true" {
				return nil
			}
			for service := range config.GetServices() {
				plugin := config.GetServicePlugin(service)
				if plugin == "" {
					continue
				}
				if err := requireHubSigner(cmd.Context(), viper.GetString("hub-url"), plugin); err != nil {
					return err
				}
			}
			return nil
		}
		return requireHubSigner(cmd.Context(), viper.GetString("hub-url"), args[0])
	}
	c.rootCmd.AddCommand(installCmd)
}

// requireHubSigner prevents a fresh install from silently turning an
// untrusted hub response into the local signer pin. The SDK enforces the pin
// during signature verification, but its empty-pin policy is intentionally
// open TOFU; pvtr requires the hub to provide the first-install identity.
func requireHubSigner(ctx context.Context, hubURL, coordinate string) error {
	name, _, ok := strings.Cut(coordinate, "@")
	namespace, pluginID, ok := strings.Cut(name, "/")
	if !ok || namespace == "" || pluginID == "" {
		return nil // Let the SDK return its canonical coordinate error.
	}

	endpoint := strings.TrimRight(hubURL, "/") + "/v1/plugins/" + url.PathEscape(namespace) + "/" + url.PathEscape(pluginID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("checking hub signer identity: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("checking hub signer identity: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil // Preserve the SDK's not-found and hub-error handling.
	}

	var detail struct {
		SignerIdentity string `json:"signer_identity"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
		return fmt.Errorf("checking hub signer identity: invalid plugin metadata: %w", err)
	}
	if strings.TrimSpace(detail.SignerIdentity) == "" {
		return fmt.Errorf("hub did not declare a signer identity for %s; refusing first install", name)
	}
	return nil
}
