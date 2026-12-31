package cmd

import (
	"errors"

	"github.com/spf13/cobra"
)

// locationsRules describes the flag that registerLocationsFlag adds.
var locationsRules = map[string]flagRules{"locations": {Args: &oneArg}}

// registerLocationsFlag adds --locations to a command that lists files without a name and shows one file with it.
func registerLocationsFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("locations", false, "Show line numbers of each entry")
}

func showLocations(cmd *cobra.Command) bool {
	show, err := cmd.Flags().GetBool("locations")
	return err == nil && show
}

// checkLocationsName rejects --locations without a name, because the list of files has no declarations.
func checkLocationsName(cmd *cobra.Command, args []string) error {
	if len(args) == 0 && showLocations(cmd) {
		return coded(codeInvalidArgument, errors.New("--locations needs a name"))
	}
	return nil
}

// selectLocations returns locations for the JSON output. Without --locations it clears them, so that the text output leaves them out too, and returns nil.
func selectLocations[T any](cmd *cobra.Command, locations *T) *T {
	if showLocations(cmd) {
		return locations
	}
	*locations = *new(T)
	return nil
}
