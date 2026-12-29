package unflatd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type aliasWarning struct {
	Enum    string
	Value   string
	Kept    string
	Omitted string
}

func requireUnreadableDir(dir string, restoreDirs *[]string) {
	GinkgoHelper()

	*restoreDirs = append(*restoreDirs, dir)
	Expect(os.Chmod(dir, 0o000)).To(Succeed())

	if _, err := os.ReadDir(dir); err == nil {
		_ = os.Chmod(dir, 0o755)
		Skip("environment bypasses directory read permission checks")
	} else {
		Expect(errors.Is(err, fs.ErrPermission)).To(
			BeTrue(),
			"expected fs.ErrPermission from ReadDir, got: %v",
			err,
		)
	}
}

func decodeAliasWarnings(logOutput []byte) []aliasWarning {
	GinkgoHelper()

	type logRecord struct {
		Level   string      `json:"level"`
		Enum    string      `json:"enum"`
		Value   json.Number `json:"value"`
		Kept    string      `json:"kept"`
		Omitted string      `json:"omitted"`
	}

	dec := json.NewDecoder(bytes.NewReader(logOutput))
	dec.UseNumber()

	var warnings []aliasWarning
	for {
		var rec logRecord
		err := dec.Decode(&rec)
		if errors.Is(err, io.EOF) {
			break
		}
		Expect(err).NotTo(HaveOccurred())
		if rec.Level != slog.LevelWarn.String() {
			continue
		}
		warnings = append(warnings, aliasWarning{
			Enum:    rec.Enum,
			Value:   rec.Value.String(),
			Kept:    rec.Kept,
			Omitted: rec.Omitted,
		})
	}
	return warnings
}

func runDecompileCLIWithLogger(logger *slog.Logger, args ...string) error {
	command := unflatd.NewCommand(logger)
	cobraCmd := command.Command()
	cobraCmd.SetArgs(args)
	return cobraCmd.ExecuteContext(context.Background())
}

var _ = Describe("Unflatd", func() {
	var (
		tmpDir      string
		inputDir    string
		outputDir   string
		restoreDirs []string
		logger      *slog.Logger
		cmd         *unflatd.Command
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "unflatd-test-*")
		Expect(err).NotTo(HaveOccurred())
		restoreDirs = nil

		inputDir = filepath.Join(tmpDir, "input")
		outputDir = filepath.Join(tmpDir, "output")

		err = os.MkdirAll(inputDir, 0o755)
		Expect(err).NotTo(HaveOccurred())

		// Setup test logger
		logger = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelDebug,
		}))

		cmd = unflatd.NewCommand(logger)

		// Set required flags via cobra command
		cobraCmd := cmd.Command()
		cobraCmd.SetContext(context.Background())
		err = cobraCmd.Flags().Set("input", inputDir)
		Expect(err).NotTo(HaveOccurred())
		err = cobraCmd.Flags().Set("output", outputDir)
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		for _, dir := range slices.Backward(restoreDirs) {
			_ = os.Chmod(dir, 0o755)
		}
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	Context("when processing valid C# files", func() {
		BeforeEach(func() {
			// Create a test C# file
			testFile := filepath.Join(inputDir, "TestEnum.cs")
			content := `
namespace FlatData;

public enum TestEnum
{
	None = 0,
	First = 1,
	Second = 2
}
`
			err := os.WriteFile(testFile, []byte(content), 0o644)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should generate flatbuffer schema files", func() {
			err := cmd.Execute(cmd.Command(), []string{})
			Expect(err).NotTo(HaveOccurred())

			// Verify output file exists
			outputFile := filepath.Join(outputDir, "TestEnum.fbs")
			Expect(outputFile).To(BeARegularFile())

			// Verify content
			content, err := os.ReadFile(outputFile)
			Expect(err).NotTo(HaveOccurred())

			schemaContent := string(content)
			Expect(schemaContent).To(ContainSubstring("namespace FlatData;"))
			Expect(schemaContent).To(ContainSubstring("enum TestEnum"))
			Expect(schemaContent).To(ContainSubstring("None = 0"))
			Expect(schemaContent).To(ContainSubstring("First = 1"))
			Expect(schemaContent).To(ContainSubstring("Second = 2"))
		})
	})

	Context("when recovering a generated FlatBuffer type", func() {
		It("should match the golden schema", func() {
			goldenCommand := unflatd.NewCommand(logger)
			cobraCmd := goldenCommand.Command()
			cobraCmd.SetContext(context.Background())
			err := cobraCmd.Flags().Set("input", filepath.Join("testdata", "recovery", "input"))
			Expect(err).NotTo(HaveOccurred())
			err = cobraCmd.Flags().Set("output", outputDir)
			Expect(err).NotTo(HaveOccurred())

			err = goldenCommand.Execute(cobraCmd, nil)
			Expect(err).NotTo(HaveOccurred())

			got, err := os.ReadFile(filepath.Join(outputDir, "TestSchema.fbs"))
			Expect(err).NotTo(HaveOccurred())
			want, err := os.ReadFile(filepath.Join("testdata", "recovery", "want", "TestSchema.fbs"))
			Expect(err).NotTo(HaveOccurred())

			normalize := func(content []byte) string {
				return strings.TrimRight(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
			}
			Expect(normalize(got)).To(Equal(normalize(want)))
		})
	})

	Context("when logger is nil", func() {
		It("should fail without modifying existing output files", func() {
			Expect(os.MkdirAll(outputDir, 0o755)).To(Succeed())
			existingPath := filepath.Join(outputDir, "TestSchema.fbs")
			const existingContent = "namespace FlatData;\ntable Preserved {\n    id: int;\n}\n"
			Expect(os.WriteFile(existingPath, []byte(existingContent), 0o600)).To(Succeed())

			args := []string{
				"-i", filepath.Join("testdata", "recovery", "input"),
				"-o", outputDir,
			}

			nilLoggerCmd := unflatd.NewCommand(nil).Command()
			nilLoggerCmd.SetArgs(args)
			err := nilLoggerCmd.ExecuteContext(context.Background())
			Expect(err).To(HaveOccurred())

			got, readErr := os.ReadFile(existingPath)
			Expect(readErr).NotTo(HaveOccurred())
			Expect(string(got)).To(Equal(existingContent))

			validCmd := unflatd.NewCommand(logger).Command()
			validCmd.SetArgs(args)
			Expect(validCmd.ExecuteContext(context.Background())).To(Succeed())

			updated, readErr := os.ReadFile(existingPath)
			Expect(readErr).NotTo(HaveOccurred())
			Expect(string(updated)).NotTo(Equal(existingContent))
		})
	})

	Context("when a reachable file declares colliding flattened type names", func() {
		It("should fail with a collision error without modifying existing output files", func() {
			Expect(os.MkdirAll(outputDir, 0o755)).To(Succeed())
			existingPath := filepath.Join(outputDir, "Same.fbs")
			const existingContent = "namespace FlatData;\ntable Preserved {\n    id: int;\n}\n"
			Expect(os.WriteFile(existingPath, []byte(existingContent), 0o600)).To(Succeed())

			sameFile := filepath.Join(inputDir, "Same.cs")
			Expect(os.WriteFile(sameFile, []byte(`namespace FlatData;
public struct Item : IFlatbufferObject {
	public int Id { get; }
	public static void AddId(FlatBufferBuilder b, int n) {}
}
public class Wrapper {
	public enum Item : int { Unknown = 0, High = 1 }
}
`), 0o600)).To(Succeed())

			err := runDecompileCLI("-i", inputDir, "-o", outputDir)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("collision"))

			got, readErr := os.ReadFile(existingPath)
			Expect(readErr).NotTo(HaveOccurred())
			Expect(string(got)).To(Equal(existingContent))
		})

		It("should succeed for distinct names in one file and unreachable duplicates in another namespace", func() {
			Expect(os.WriteFile(filepath.Join(inputDir, "Same.cs"), []byte(`namespace FlatData;
public struct Item : IFlatbufferObject {
	public int Id { get; }
	public static void AddId(FlatBufferBuilder b, int n) {}
}
public class Wrapper {
	public enum Choice : int { Unknown = 0, High = 1 }
}
`), 0o600)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(inputDir, "ExternalDup.cs"), []byte(`namespace External;
public struct Item : IFlatbufferObject {
	public int Id { get; }
	public static void AddId(FlatBufferBuilder b, int n) {}
}
public class Wrapper {
	public enum Item : int { Unknown = 0, High = 1 }
}
`), 0o600)).To(Succeed())

			Expect(runDecompileCLI("-i", inputDir, "-o", outputDir)).To(Succeed())

			schemas := readDirSchemas(outputDir)
			Expect(schemas).To(HaveKey("Same.fbs"))
			Expect(schemas).NotTo(HaveKey("ExternalDup.fbs"))
			Expect(schemas["Same.fbs"]).To(ContainSubstring("table Item {"))
			Expect(schemas["Same.fbs"]).To(ContainSubstring("enum Choice: int {"))
		})
	})

	Context("when input directory doesn't exist", func() {
		It("should return fs.ErrNotExist without creating missing input or output directories", func() {
			missingInput := filepath.Join(tmpDir, "missing")
			nestedOutput := filepath.Join(missingInput, "out")

			err := runDecompileCLI("-i", missingInput, "-o", nestedOutput)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, fs.ErrNotExist)).To(BeTrue())

			_, inputStatErr := os.Stat(missingInput)
			Expect(errors.Is(inputStatErr, fs.ErrNotExist)).To(BeTrue())
			_, outputStatErr := os.Stat(nestedOutput)
			Expect(errors.Is(outputStatErr, fs.ErrNotExist)).To(BeTrue())
		})
	})

	Context("when input path is a file instead of a directory", func() {
		It("should return an error without creating the output directory", func() {
			inputFile := filepath.Join(tmpDir, "not-a-dir.cs")
			Expect(os.WriteFile(inputFile, []byte("namespace FlatData;"), 0o600)).To(Succeed())

			err := runDecompileCLI("-i", inputFile, "-o", outputDir)
			Expect(err).To(HaveOccurred())

			_, outputStatErr := os.Stat(outputDir)
			Expect(errors.Is(outputStatErr, fs.ErrNotExist)).To(BeTrue())
		})
	})

	Context("when input directory is empty", func() {
		It("should succeed and create an empty output directory", func() {
			err := runDecompileCLI("-i", inputDir, "-o", outputDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(outputDir).To(BeADirectory())
			Expect(readDirSchemas(outputDir)).To(BeEmpty())
		})
	})

	Context("when input directory or subdirectory is unreadable", func() {
		It("fails on an unreadable root directory, preserves output, and recovers after chmod", func() {
			Expect(os.WriteFile(
				filepath.Join(inputDir, "Sample.cs"),
				[]byte("namespace FlatData;\npublic enum Sample : int { None = 0, Ready = 1 }\n"),
				0o600,
			)).To(Succeed())

			requireUnreadableDir(inputDir, &restoreDirs)

			freshOut := filepath.Join(tmpDir, "fresh-out")
			err := runDecompileCLI("-i", inputDir, "-o", freshOut)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, fs.ErrPermission)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring(strconv.Quote(inputDir)))
			_, freshStatErr := os.Stat(freshOut)
			Expect(errors.Is(freshStatErr, fs.ErrNotExist)).To(BeTrue())

			existingOut := filepath.Join(tmpDir, "existing-out")
			Expect(os.MkdirAll(existingOut, 0o755)).To(Succeed())
			const preserved = "namespace FlatData;\ntable Preserved {\n    id: int;\n}\n"
			Expect(os.WriteFile(filepath.Join(existingOut, "Sample.fbs"), []byte(preserved), 0o600)).To(Succeed())

			err = runDecompileCLI("-i", inputDir, "-o", existingOut)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, fs.ErrPermission)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring(strconv.Quote(inputDir)))
			Expect(readDirSchemas(existingOut)).To(Equal(map[string]string{
				"Sample.fbs": preserved,
			}))

			Expect(os.Chmod(inputDir, 0o755)).To(Succeed())
			Expect(runDecompileCLI("-i", inputDir, "-o", freshOut)).To(Succeed())
			Expect(readDirSchemas(freshOut)).To(HaveKeyWithValue(
				"Sample.fbs",
				ContainSubstring("Ready = 1,"),
			))
		})

		It("fails on an unreadable subdirectory with readable siblings, preserves output, and recovers", func() {
			readableDir := filepath.Join(inputDir, "readable")
			blockedDir := filepath.Join(inputDir, "blocked")
			Expect(os.MkdirAll(readableDir, 0o755)).To(Succeed())
			Expect(os.MkdirAll(blockedDir, 0o755)).To(Succeed())
			Expect(os.WriteFile(
				filepath.Join(readableDir, "Readable.cs"),
				[]byte("namespace FlatData;\npublic enum Readable : int { None = 0, Ok = 1 }\n"),
				0o600,
			)).To(Succeed())
			Expect(os.WriteFile(
				filepath.Join(blockedDir, "Hidden.cs"),
				[]byte("namespace FlatData;\npublic enum Hidden : int { None = 0, Secret = 2 }\n"),
				0o600,
			)).To(Succeed())

			requireUnreadableDir(blockedDir, &restoreDirs)

			freshOut := filepath.Join(tmpDir, "subdir-fresh-out")
			err := runDecompileCLI("-i", inputDir, "-o", freshOut)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, fs.ErrPermission)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring(strconv.Quote(inputDir)))
			Expect(err.Error()).To(ContainSubstring("blocked"))
			_, freshStatErr := os.Stat(freshOut)
			Expect(errors.Is(freshStatErr, fs.ErrNotExist)).To(BeTrue())

			existingOut := filepath.Join(tmpDir, "subdir-existing-out")
			Expect(os.MkdirAll(existingOut, 0o755)).To(Succeed())
			const preserved = "namespace FlatData;\nenum Readable: int {\n    Preserved = 99,\n}\n"
			Expect(os.WriteFile(filepath.Join(existingOut, "Readable.fbs"), []byte(preserved), 0o600)).To(Succeed())

			err = runDecompileCLI("-i", inputDir, "-o", existingOut)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, fs.ErrPermission)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring(strconv.Quote(inputDir)))
			Expect(err.Error()).To(ContainSubstring("blocked"))
			Expect(readDirSchemas(existingOut)).To(Equal(map[string]string{
				"Readable.fbs": preserved,
			}))

			Expect(os.Chmod(blockedDir, 0o755)).To(Succeed())
			Expect(runDecompileCLI("-i", inputDir, "-o", freshOut)).To(Succeed())
			schemas := readDirSchemas(freshOut)
			Expect(schemas).To(HaveLen(2))
			Expect(schemas["Readable.fbs"]).To(ContainSubstring("Ok = 1,"))
			Expect(schemas["Hidden.fbs"]).To(ContainSubstring("Secret = 2,"))
		})
	})

	Context("when enums declare duplicate numeric values", func() {
		It("keeps the first declared member, warns per omitted alias, and ignores unrelated namespaces", func() {
			writeSourceFiles(inputDir, map[string]string{
				"SignedMinDup.cs": `namespace FlatData;
public enum SignedMinDup : sbyte {
	Ok = 0,
	Unknown = -1,
	Invalid = -1
}
`,
				"TripleDup.cs": `namespace FlatData;
public enum TripleDup : int {
	First = 1,
	Wind = 3,
	End = 3,
	Alias = 3,
	None = 0
}
`,
				"UnsignedDup.cs": `namespace FlatData;
public enum UnsignedDup : byte {
	Top = 255,
	Max = 255,
	Zero = 0,
	None = 0,
	Mid = 128
}
`,
				"foreign/RemoteFlag.cs": `namespace Foreign.Domain;
public enum RemoteFlag : int {
	Beta = 2,
	Alpha = 2,
	Zero = 0
}
`,
				"Holder.cs": `using Foreign.Domain;
namespace FlatData;
public struct Holder : IFlatbufferObject {
	public RemoteFlag Flag { get; }
	public static void AddFlag(FlatBufferBuilder builder, RemoteFlag v) { }
}
`,
				"CleanEnum.cs": `namespace FlatData;
public enum CleanEnum : int {
	Zero = 0,
	One = 1
}
`,
				"unrelated/IgnoredDup.cs": `namespace Unrelated;
public enum IgnoredDup : int {
	Alpha = 1,
	Beta = 1
}
`,
			})

			var logBuf bytes.Buffer
			infoLogger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{
				Level: slog.LevelInfo,
			}))

			err := runDecompileCLIWithLogger(infoLogger, "-i", inputDir, "-o", outputDir)
			Expect(err).NotTo(HaveOccurred())

			schemas := readDirSchemas(outputDir)
			Expect(schemas).To(HaveLen(6))
			Expect(schemas).NotTo(HaveKey("IgnoredDup.fbs"))

			Expect(schemas["SignedMinDup.fbs"]).To(Equal(strings.Join([]string{
				"namespace FlatData;",
				"",
				"enum SignedMinDup: byte {",
				"    Unknown = -1,",
				"    Ok = 0,",
				"}",
			}, "\n")))

			Expect(schemas["TripleDup.fbs"]).To(Equal(strings.Join([]string{
				"namespace FlatData;",
				"",
				"enum TripleDup: int {",
				"    None = 0,",
				"    First = 1,",
				"    Wind = 3,",
				"}",
			}, "\n")))

			Expect(schemas["UnsignedDup.fbs"]).To(Equal(strings.Join([]string{
				"namespace FlatData;",
				"",
				"enum UnsignedDup: ubyte {",
				"    Zero = 0,",
				"    Mid = 128,",
				"    Top = 255,",
				"}",
			}, "\n")))

			Expect(schemas["RemoteFlag.fbs"]).To(Equal(strings.Join([]string{
				"// arona-unflatd: source-enum Foreign.Domain.RemoteFlag",
				"namespace FlatData;",
				"",
				"enum RemoteFlag: int {",
				"    Zero = 0,",
				"    Beta = 2,",
				"}",
			}, "\n")))

			Expect(schemas["CleanEnum.fbs"]).To(Equal(strings.Join([]string{
				"namespace FlatData;",
				"",
				"enum CleanEnum: int {",
				"    Zero = 0,",
				"    One = 1,",
				"}",
			}, "\n")))

			Expect(decodeAliasWarnings(logBuf.Bytes())).To(ConsistOf(
				aliasWarning{Enum: "SignedMinDup", Value: "-1", Kept: "Unknown", Omitted: "Invalid"},
				aliasWarning{Enum: "TripleDup", Value: "3", Kept: "Wind", Omitted: "End"},
				aliasWarning{Enum: "TripleDup", Value: "3", Kept: "Wind", Omitted: "Alias"},
				aliasWarning{Enum: "UnsignedDup", Value: "0", Kept: "Zero", Omitted: "None"},
				aliasWarning{Enum: "UnsignedDup", Value: "255", Kept: "Top", Omitted: "Max"},
				aliasWarning{Enum: "RemoteFlag", Value: "2", Kept: "Beta", Omitted: "Alpha"},
			))
		})
	})

	Context("when command context is canceled", func() {
		It("should stop C# parsing", func() {
			testFile := filepath.Join(inputDir, "Canceled.cs")
			err := os.WriteFile(testFile, []byte("namespace FlatData; public enum Canceled { None = 0 }"), 0o600)
			Expect(err).NotTo(HaveOccurred())

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			cobraCmd := cmd.Command()
			cobraCmd.SetContext(ctx)

			err = cmd.Execute(cobraCmd, nil)

			Expect(err).To(MatchError(ContainSubstring("context canceled")))
		})
	})
})
