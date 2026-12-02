package cmd

import (
	"fmt"

	"github.com/rs/zerolog/log"

	"github.com/openchami/magellan/internal/format"
	urlx "github.com/openchami/magellan/internal/url"
	"github.com/openchami/magellan/pkg/crawler"
	"github.com/openchami/magellan/pkg/models"
	"github.com/openchami/magellan/pkg/secrets"
	"github.com/spf13/cobra"
)

var crawlOutputFormat format.DataFormat = format.FORMAT_JSON

// The `crawl` command walks a collection of Redfish endpoints to collect
// specfic inventory detail. This command only expects host names and does
// not require a scan to be performed beforehand.
var CrawlCmd = &cobra.Command{
	Use: "crawl <bmc_host>",
	Example: `  # crawl a single BMC node for hardware inventory
  magellan crawl http://nid0001
  
  # crawl BMC node with specified username and password
  magellan crawl https://bmc.example.com -i -u $username -p $password
  
  # crawl BMC node using secrets store with credentials
  magellan secrets generatekey -o key.txt
  export MASTER_KEY=$(cat key.txt)
  magellan secrets store $username $password
  magellan crawl --secrets-file secrets.json
  `,
	Short: "Crawl a single BMC for inventory information",
	Long: `Crawl a single BMC for inventory information with URI. This command
bypasses the scan and the cache. It is used only to retrieve inventory data
directly. Otherwise, use 'scan' and 'collect' instead.
	
See 'magellan-crawl(1)' for more details. See 'magellan(1)' for a list of 
available environment variables.`,
	Args: func(cmd *cobra.Command, args []string) error {
		// Validate that the only argument is a valid URI
		var err error
		if err := cobra.ExactArgs(1)(cmd, args); err != nil {
			return err
		}
		args[0], err = urlx.Sanitize(args[0])
		if err != nil {
			return fmt.Errorf("failed to sanitize URI: %w", err)
		}
		return nil
	},
	Run: func(cmd *cobra.Command, args []string) {
		var (
			uri    = args[0]
			store  secrets.SecretStore
			output []byte
			err    error
		)

		if username != "" && password != "" {
			// First, try and load credentials from --username and --password if both are set.
			log.Debug().Str("uri", uri).Msgf("--username and --password specified, using them for BMC credentials")
			store = secrets.NewStaticStore(username, password)
		} else {
			// Alternatively, locate specific credentials (falling back to default) and override those
			// with --username or --password if either are passed.
			log.Debug().Str("uri", uri).Msgf("one or both of --username and --password NOT passed, attempting to obtain missing credentials from secret store at %s", secretsFile)
			if store, err = openSecretStore(secretsFile); err != nil {
				log.Error().Str("uri", uri).Err(err).Msg("failed to open credential store")
				return
			}

			store = credentialOverrides{store, username, password}
		}

		var (
			systems  []models.InventoryDetail
			managers []models.Manager
			config   = crawler.CrawlerConfig{
				URI:             uri,
				CredentialStore: store,
				Insecure:        insecureScope.BMC(),
				UseDefault:      true,
			}
		)

		systems, err = crawler.CrawlBMCForSystems(config)
		if err != nil {
			log.Error().Err(err).Msg("failed to crawl BMC for systems")
		}
		managers, err = crawler.CrawlBMCForManagers(config)
		if err != nil {
			log.Error().Err(err).Msg("failed to crawl BMC for managers")
		}

		// print the formatted output
		output, err = format.MarshalData(map[string]any{
			"Systems":  systems,
			"Managers": managers,
		}, crawlOutputFormat)
		if err != nil {
			log.Error().Err(err).Msg("failed to marshal output JSON")
			return
		}
		if showOutput {
			fmt.Println(string(output))
		}
	},
}

func init() {
	CrawlCmd.Flags().StringVarP(&username, "username", "u", "", "Set the username for the BMC.")
	CrawlCmd.Flags().StringVarP(&password, "password", "p", "", "Set the password for the BMC.")
	registerInsecureFlag(CrawlCmd, "Skip TLS certificate verification for Redfish request.")
	CrawlCmd.Flags().StringVarP(&secretsFile, "secrets-file", "f", "secrets.json", "Set the secrets file with BMC credentials.")
	CrawlCmd.Flags().BoolVar(&showOutput, "show-output", false, "Show the hardware inventory found from BMC.")
	CrawlCmd.Flags().VarP(&crawlOutputFormat, "output-format", "F", "Set the output format (json|yaml).")

	checkRegisterFlagCompletionError(CrawlCmd.RegisterFlagCompletionFunc("output-format", completionFormatData))

	rootCmd.AddCommand(CrawlCmd)
}
