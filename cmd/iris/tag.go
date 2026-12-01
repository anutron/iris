package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/anutron/iris/internal/argus"
	"github.com/anutron/iris/internal/config"
	"github.com/anutron/iris/internal/verbs"
)

func newTagCmd() *cobra.Command {
	var (
		tag     string
		message string
		target  string
	)

	cmd := &cobra.Command{
		Use:   "tag <task-id>",
		Short: "Create an annotated tag at a commit and push it to origin",
		Long:  "Create and push an annotated tag to origin. The target ref or SHA defaults to origin/<default-branch>. Refuses if the tag already exists locally or on origin.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			taskID := args[0]
			cfg := config.Default()
			token, err := cfg.LoadToken()
			if err != nil {
				return err
			}

			ports := argus.NewPortsClient(cfg.ArgusSocketPath)
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
			apiPort, _, err := ports.Ports(ctx)
			cancel()
			if err != nil {
				return fmt.Errorf("iris: argus socket Ports: %w", err)
			}
			client := argus.New(fmt.Sprintf("http://127.0.0.1:%d", apiPort), token)

			result, err := verbs.Tag(cmd.Context(), verbs.TagInput{
				Client: client, TaskID: taskID, Tag: tag, Message: message, Target: target,
			})
			if err != nil {
				return err
			}
			body, _ := json.MarshalIndent(result, "", "  ")
			fmt.Fprintln(cmd.OutOrStdout(), string(body))
			return nil
		},
	}
	cmd.Flags().StringVar(&tag, "tag", "", "tag name (required)")
	cmd.Flags().StringVar(&message, "message", "", "annotation message (default \"Released by iris\")")
	cmd.Flags().StringVar(&target, "target", "", "commit ref or SHA (default origin/<default-branch>)")
	_ = cmd.MarkFlagRequired("tag")
	return cmd
}
