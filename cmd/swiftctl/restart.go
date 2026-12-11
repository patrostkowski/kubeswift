package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/kubeswift-io/kubeswift/internal/actions"
)

var restartForce bool

var restartCmd = &cobra.Command{
	Use:          "restart [guest-name]",
	Short:        "Restart a SwiftGuest",
	SilenceUsage: true,
	Long: `Restart a SwiftGuest by deleting its launcher pod.
The controller recreates the pod from the current spec; swiftletd launches the VM again.
The VM gets an ACPI power-off first; --force kills it at once instead, like a reset button.
A guest that shut down from inside is powered on again. Requires spec.runPolicy other than Stopped.`,
	Example: `  swiftctl restart sample
  swiftctl restart sample --force
  swiftctl -n myns restart my-guest`,
	Args: cobra.ExactArgs(1),
	RunE: runRestart,
}

func init() {
	restartCmd.Flags().BoolVar(&restartForce, "force", false, "Kill the VM at once instead of an ACPI power-off")
}

func runRestart(cmd *cobra.Command, args []string) error {
	guestName := args[0]
	ns := getNamespace()

	dyn, err := newDynamicClient()
	if err != nil {
		return err
	}

	restart := actions.Restart
	if restartForce {
		restart = actions.ForceRestart
	}
	if _, err := restart(context.Background(), dyn, ns, guestName); err != nil {
		if errors.Is(err, actions.ErrGuestStopped) {
			return fmt.Errorf("guest %s/%s has runPolicy=Stopped; use 'swiftctl start' first", ns, guestName)
		}
		return fmt.Errorf("failed to restart guest: %w", err)
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Restarted %s/%s (pod deleted, controller will recreate)\n", ns, guestName)
	return nil
}
