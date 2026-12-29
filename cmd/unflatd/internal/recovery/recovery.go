package recovery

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

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd/internal/conversion"
	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/query"
)

const sourceEnumCommentPrefix = "// arona-unflatd: source-enum "

// Options configures a schema recovery run.
type Options struct {
	Input     string
	Output    string
	Namespace string
}

type runner struct {
	opts      Options
	logger    *slog.Logger
	converter *conversion.SchemaConverter
}

// Run parses C# files under opts.Input, resolves reachable types for opts.Namespace, and writes
// the recovered FlatBuffer schemas sequentially to opts.Output. It returns an error without
// creating opts.Output or modifying existing output files if ctx or logger is nil, ctx is already
// canceled on entry, opts.Input is missing (matching fs.ErrNotExist via errors.Is), not a
// directory, or scanning/reading opts.Input fails (preserving underlying I/O errors such as
// fs.ErrPermission via errors.Is). Cancellation after entry stops before the next file. Writes
// are per-file and non-atomic, so cancellation or an I/O error during writing can leave earlier
// files written.
func Run(ctx context.Context, opts Options, logger *slog.Logger) error {
	if ctx == nil {
		return errors.New("recovery context is nil")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("recovery context: %w", err)
	}
	if logger == nil {
		return errors.New("recovery logger is nil")
	}

	if err := validateInputDir(opts.Input); err != nil {
		return err
	}

	logger.DebugContext(
		ctx,
		"Decompiling C# code",
		"input", opts.Input,
		"output", opts.Output,
		"namespace", opts.Namespace,
	)

	files, err := doublestar.Glob(os.DirFS(opts.Input), "**/*.cs", doublestar.WithFailOnIOErrors())
	if err != nil {
		return fmt.Errorf("failed to glob input directory %q: %w", opts.Input, err)
	}
	slices.Sort(files)
	logger.DebugContext(ctx, "Found files", "count", len(files))

	parser, err := query.NewParser()
	if err != nil {
		return fmt.Errorf("failed to create parser: %w", err)
	}

	r := &runner{
		opts:      opts,
		logger:    logger,
		converter: conversion.NewSchemaConverter(logger),
	}

	parsedUnits, err := r.processFiles(ctx, files, parser)
	if err != nil {
		return err
	}

	// Create output directory only after scanning and parsing succeed; collision checks need it.
	if err = os.MkdirAll(opts.Output, 0o700); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	resolver := newSchemaResolver(parsedUnits)
	filteredFiles, err := resolver.resolveReachable(opts.Namespace, opts.Output)
	if err != nil {
		return fmt.Errorf("failed to resolve schemas for namespace %q: %w", opts.Namespace, err)
	}

	return r.writeSchemas(ctx, filteredFiles)
}

func validateInputDir(inputDir string) error {
	info, err := os.Stat(inputDir)
	if err != nil {
		return fmt.Errorf("stat input directory %q: %w", inputDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("input path %q is not a directory", inputDir)
	}
	return nil
}

func (r *runner) processFiles(
	ctx context.Context,
	files []string,
	parser *query.Parser,
) ([]parsedUnit, error) {
	parsedUnits := make([]parsedUnit, 0, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("processing source files: %w", err)
		}

		fullPath := filepath.Join(r.opts.Input, file)
		r.logger.InfoContext(ctx, "Processing file", "file", fullPath)
		fileInfo, err := parser.ProcessFile(ctx, fullPath)
		if err != nil {
			return nil, fmt.Errorf("failed to process file: %w", err)
		}

		schema, err := r.converter.Convert(fileInfo)
		if err != nil {
			if errors.Is(err, conversion.ErrNoTablesOrEnumsFound) {
				r.logger.DebugContext(ctx, "No tables or enums found in file", "file", fullPath)
				continue
			}
			return nil, fmt.Errorf("failed to convert flatbuffer: %w", err)
		}

		r.logger.DebugContext(ctx, "FlatBuffer schema", "fbs", schema)
		r.logger.InfoContext(ctx, "Generated FlatBuffer schema", "file", fullPath)
		parsedUnits = append(parsedUnits, parsedUnit{
			path:       fullPath,
			schema:     schema,
			outputStem: strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath)),
			namespace:  fileInfo.Namespace,
			usings:     fileInfo.Usings,
		})
	}

	return parsedUnits, nil
}

func (r *runner) deduplicateSchemaEnumAliases(ctx context.Context, resolved resolvedFile) {
	for i := range resolved.schema.Enums {
		resolved.schema.Enums[i].Values = r.deduplicateEnumValues(
			ctx,
			resolved.path,
			resolved.schema.Enums[i],
		)
	}
}

func (r *runner) deduplicateEnumValues(
	ctx context.Context,
	sourcePath string,
	enum fbs.Enum,
) []fbs.EnumValue {
	if len(enum.Values) <= 1 {
		return enum.Values
	}

	var deduped []fbs.EnumValue
	kept := enum.Values[0]

	for i := 1; i < len(enum.Values); i++ {
		val := enum.Values[i]
		if sameEnumValue(kept.Value, val.Value) {
			if deduped == nil {
				deduped = make([]fbs.EnumValue, i, len(enum.Values)-1)
				copy(deduped, enum.Values[:i])
			}
			r.logger.WarnContext(
				ctx,
				"Omitting duplicate enum alias",
				"enum", enum.Name,
				"value", val.Value,
				"kept", kept.Name,
				"omitted", val.Name,
				"file", sourcePath,
			)
			continue
		}
		if deduped != nil {
			deduped = append(deduped, val)
		}
		kept = val
	}
	if deduped == nil {
		return enum.Values
	}
	return deduped
}

func sameEnumValue(left, right any) bool {
	switch l := left.(type) {
	case int64:
		r, ok := right.(int64)
		return ok && l == r
	case uint64:
		r, ok := right.(uint64)
		return ok && l == r
	default:
		return false
	}
}

func (r *runner) writeSchemas(ctx context.Context, resolvedFiles []resolvedFile) error {
	for _, resolved := range resolvedFiles {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("writing FlatBuffer schemas: %w", err)
		}

		r.deduplicateSchemaEnumAliases(ctx, resolved)

		outputPath := filepath.Join(r.opts.Output, resolved.outputStem+".fbs")
		r.logger.DebugContext(ctx, "Schema", "schema", resolved.schema)
		r.logger.InfoContext(ctx, "Writing FlatBuffer schema", "file", outputPath)
		result := renderSchema(resolved)
		r.logger.DebugContext(ctx, "Generated FlatBuffer source code", "result", result)
		if writeErr := os.WriteFile(outputPath, []byte(result), 0o600); writeErr != nil {
			return fmt.Errorf("failed to write FlatBuffer schema: %w", writeErr)
		}
	}
	return nil
}

func renderSchema(resolved resolvedFile) string {
	v := fbs.NewSchemaVisitor()
	body := v.VisitSchema(resolved.schema)
	if resolved.sourceEnum == "" {
		return body
	}
	return sourceEnumCommentPrefix + resolved.sourceEnum + "\n" + body
}
