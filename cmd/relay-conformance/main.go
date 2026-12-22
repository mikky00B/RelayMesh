package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/conformance"
	"github.com/mikky00B/RelayMesh/internal/core"
)

func main() {
	var (
		cmdBin    string
		cmdArgs   []string
		adapterID string
		asJSON    bool
	)

	root := &cobra.Command{
		Use:   "relay-conformance",
		Short: "Black-box conformance test suite for external RelayMesh stdio JSON-RPC 2.0 adapters",
		RunE: func(cmd *cobra.Command, _ []string) error {
			manifest := adapter.Manifest{
				ID:               adapterID,
				AdapterName:      "@community/adapter-" + adapterID,
				DisplayName:      adapterID,
				Version:          "0.1.0",
				WakeMode:         adapter.WakePushRPC,
				DefaultTrustTier: core.TrustT1Sandboxed,
			}
			plugin := adapter.NewStdioPlugin(manifest, cmdBin, cmdArgs...)
			rep := conformance.Run(context.Background(), plugin)

			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				_ = enc.Encode(rep)
			} else {
				fmt.Fprintf(os.Stdout, "RelayMesh Adapter Conformance — %s\n", rep.AdapterID)
				for _, c := range rep.Checks {
					status := "PASS"
					if !c.Passed {
						status = "FAIL"
					}
					fmt.Fprintf(os.Stdout, "  [%s] %-20s (%dms) %s\n", status, c.Name, c.DurationMs, c.Details)
				}
				fmt.Fprintf(os.Stdout, "Result: %d/%d checks passed\n", rep.PassedCount, rep.Total)
			}

			if !rep.Passed {
				os.Exit(1)
			}
			return nil
		},
	}

	root.Flags().StringVar(&cmdBin, "cmd", "", "Executable command to launch the adapter plugin (required)")
	root.Flags().StringArrayVar(&cmdArgs, "args", nil, "Arguments passed to --cmd (repeatable)")
	root.Flags().StringVar(&adapterID, "id", "plugin-under-test", "Initial adapter ID placeholder before register")
	root.Flags().BoolVar(&asJSON, "json", false, "Print report as JSON")
	_ = root.MarkFlagRequired("cmd")

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
