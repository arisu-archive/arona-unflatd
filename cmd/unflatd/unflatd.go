package unflatd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/spf13/cobra"

	"github.com/arisu-archive/arona-unflatd/cmd"
	"github.com/arisu-archive/arona-unflatd/cmd/unflatd/internal/conversion"
	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/query"
)

const sourceEnumCommentPrefix = "// arona-unflatd: source-enum "

type Command struct {
	cmd       *cobra.Command
	converter *conversion.SchemaConverter
	logger    *slog.Logger
	opts      Options
}

func NewCommand(logger *slog.Logger) *Command {
	unflatd := &Command{
		converter: conversion.NewSchemaConverter(logger),
		logger:    logger,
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
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("command context: %w", err)
	}

	c.logger.Debug("Decompiling C# code", "input", c.opts.input, "output", c.opts.output, "namespace", c.opts.namespace)
	// Create output directory if not exists
	if err := os.MkdirAll(c.opts.output, 0o700); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	files, err := doublestar.Glob(os.DirFS(c.opts.input), "**/*.cs")
	if err != nil {
		return fmt.Errorf("failed to glob input directory: %w", err)
	}
	slices.Sort(files)
	c.logger.Debug("Found files", "count", len(files))

	parser, err := query.NewParser()
	if err != nil {
		return fmt.Errorf("failed to create parser: %w", err)
	}
	parsedUnits, err := c.processFiles(ctx, files, parser)
	if err != nil {
		return err
	}

	resolver := newSchemaResolver(parsedUnits)
	filteredFiles, err := resolver.resolveReachable(c.opts.namespace, c.opts.output)
	if err != nil {
		return fmt.Errorf("failed to resolve schemas for namespace %q: %w", c.opts.namespace, err)
	}

	// Write all the schemas to output.
	for _, resolved := range filteredFiles {
		file := resolved.file
		baseFile := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
		outputPath := filepath.Join(c.opts.output, baseFile+".fbs")
		c.logger.Debug("Schema", "schema", file.Schema)
		c.logger.Info("Writing FlatBuffer schema", "file", outputPath)
		result := renderSchema(resolved)
		c.logger.Debug("Generated FlatBuffer source code", "result", result)
		if writeErr := os.WriteFile(outputPath, []byte(result), 0o600); writeErr != nil {
			return fmt.Errorf("failed to write FlatBuffer schema: %w", writeErr)
		}
	}
	return nil
}

func renderSchema(resolved resolvedFile) string {
	v := fbs.NewSchemaVisitor()
	body := v.VisitSchema(resolved.file.Schema)
	if resolved.sourceEnum == "" {
		return body
	}
	return sourceEnumCommentPrefix + resolved.sourceEnum + "\n" + body
}

func (c *Command) processFiles(
	ctx context.Context,
	files []string,
	parser *query.Parser,
) ([]parsedUnit, error) {
	parsedUnits := make([]parsedUnit, 0, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("processing source files: %w", err)
		}

		fullPath := filepath.Join(c.opts.input, file)
		c.logger.InfoContext(ctx, "Processing file", "file", fullPath)
		fileInfo, err := parser.ProcessFile(ctx, fullPath)
		if err != nil {
			return nil, fmt.Errorf("failed to process file: %w", err)
		}

		schema, err := c.converter.Convert(fileInfo)
		if err != nil {
			if errors.Is(err, conversion.ErrNoTablesOrEnumsFound) {
				c.logger.DebugContext(ctx, "No tables or enums found in file", "file", fullPath)
				continue
			}
			return nil, fmt.Errorf("failed to convert flatbuffer: %w", err)
		}

		c.logger.DebugContext(ctx, "FlatBuffer schema", "fbs", schema)
		c.logger.InfoContext(ctx, "Generated FlatBuffer schema", "file", fullPath)
		parsedUnits = append(parsedUnits, parsedUnit{
			file:       ProcessedFile{Path: fullPath, Schema: schema},
			outputStem: strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath)),
			namespace:  fileInfo.Namespace,
			usings:     fileInfo.Usings,
		})
	}

	return parsedUnits, nil
}
