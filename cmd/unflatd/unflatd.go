package unflatd

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/arisu-archive/arona-unflatd/cmd"
	"github.com/arisu-archive/arona-unflatd/cmd/unflatd/internal/recovery"
	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
)

type Command struct {
	cmd    *cobra.Command
	logger *slog.Logger
	opts   Options
}

func NewCommand(logger *slog.Logger) *Command {
	unflatd := &Command{
		logger: logger,
	}
	cobraCmd := &cobra.Command{
		Use:               "decompile",
		Aliases:           []string{"d"},
		Short:             "Generate FlatBuffer schema from decompiled C# code",
		SilenceErrors:     true,
		SilenceUsage:      true,
		Args:              cobra.NoArgs,
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE:              cmd.RunE("decompile", logger, unflatd.Execute),
	}
	cobraCmd.Flags().StringVarP(&unflatd.opts.input, "input", "i", "", "Input directory containing decompiled C# code")
	cobraCmd.Flags().StringVarP(
		&unflatd.opts.output,
		"output",
		"o",
		"",
		"Output directory for the generated FlatBuffer schema",
	)
	cobraCmd.Flags().StringVarP(
		&unflatd.opts.namespace,
		"namespace",
		"n",
		"FlatData",
		"Filter out the mismatched namespace in the generated FlatBuffer schema",
	)
	if err := cobraCmd.MarkFlagRequired("input"); err != nil {
		panic("failed to mark input flag as required: " + err.Error())
	}
	if err := cobraCmd.MarkFlagRequired("output"); err != nil {
		panic("failed to mark output flag as required: " + err.Error())
	}

	unflatd.cmd = cobraCmd
	return unflatd
}

func (c *Command) Command() *cobra.Command {
	return c.cmd
}

type ProcessedFile struct {
	Path   string
	Schema *fbs.Schema
}

func (c *Command) Execute(cobraCmd *cobra.Command, _ []string) error {
	ctx := cobraCmd.Context()
	if ctx == nil {
		return errors.New("command context is nil")
	}

	opts := recovery.Options{
		Input:     c.opts.input,
		Output:    c.opts.output,
		Namespace: c.opts.namespace,
	}
	if err := recovery.Run(ctx, opts, c.logger); err != nil {
		return fmt.Errorf("recover schemas: %w", err)
	}
	return nil
}
