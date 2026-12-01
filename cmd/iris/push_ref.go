package main

import (
	"github.com/spf13/cobra"

	"github.com/anutron/iris/internal/verbs"
)

func newPushRefCmd() *cobra.Command {
	var opts verbs.PushRefOptions
	cmd := &cobra.Command{
		Use:   "push-ref <task-id>",
		Short: "Push an explicit source ref or SHA to a named remote branch or tag",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCLIClient(cmd.Context())
			if err != nil {
				return err
			}
			result, err := verbs.PushRef(cmd.Context(), client, args[0], opts)
			if err != nil {
				return err
			}
			return printJSON(cmd, result)
		},
	}
	cmd.Flags().StringVar(&opts.Source, "source", "", "local ref or SHA, optionally with ^{commit} to peel a tag (required)")
	cmd.Flags().StringVar(&opts.Destination, "destination", "", "full remote refs/heads/... or refs/tags/... name (required)")
	cmd.Flags().StringVar(&opts.Remote, "remote", "origin", "configured Git remote name")
	cmd.Flags().BoolVar(&opts.ForceWithLease, "force-with-lease", false, "allow a rewrite only if the destination matches the lease")
	cmd.Flags().StringVar(&opts.ExpectedSHA, "expected-sha", "", "full destination SHA for the lease (default: observed remote SHA)")
	_ = cmd.MarkFlagRequired("source")
	_ = cmd.MarkFlagRequired("destination")
	return cmd
}
