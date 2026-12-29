//go:build flatc

package unflatd_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	flatcGoNamespace  = "flatdata"
	flatcGoModuleName = "github.com/arisu-archive/arona-flatbuffers/go"
)

type flatcRejectionCase struct {
	schemaName      string
	content         string
	wantDiagnostics []string
}

func resolveFlatcBinary() string {
	GinkgoHelper()

	bin := strings.TrimSpace(os.Getenv("FLATC"))
	if bin == "" {
		bin = "flatc"
	}

	resolved, err := exec.LookPath(bin)
	Expect(err).NotTo(
		HaveOccurred(),
		"flatc binary %q must be available when running flatc integration tests (set FLATC=/path/to/flatc)",
		bin,
	)
	return resolved
}

func runCommandInDir(dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func compileSchemaForGo(flatcBin, schemaDir, outDir, schemaPath string) (string, error) {
	return runCommandInDir(
		"",
		flatcBin,
		"--go",
		"--go-namespace", flatcGoNamespace,
		"--go-module-name", flatcGoModuleName,
		"-I", schemaDir,
		"-o", outDir,
		schemaPath,
	)
}

func compileSchemaForPython(flatcBin, schemaDir, outDir, schemaPath string) (string, error) {
	return runCommandInDir(
		"",
		flatcBin,
		"--python",
		"--gen-object-api",
		"-I", schemaDir,
		"-o", outDir,
		schemaPath,
	)
}

func initTempGoModule(dir string) {
	GinkgoHelper()

	goMod := "module " + flatcGoModuleName + "\n\ngo 1.25.0\n"
	Expect(os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600)).To(Succeed())
}

func buildGeneratedGoEnum(moduleDir, buildDir, enumGoPath string) (string, error) {
	outName := strings.TrimSuffix(filepath.Base(enumGoPath), ".go") + ".a"
	outPath := filepath.Join(buildDir, outName)
	return runCommandInDir(moduleDir, "go", "build", "-o", outPath, enumGoPath)
}

func expectNonEmptyFile(path string) {
	GinkgoHelper()

	info, err := os.Stat(path)
	Expect(err).NotTo(HaveOccurred(), "expected generated file %s", path)
	Expect(info.Mode().IsRegular()).To(BeTrue(), "expected regular file %s", path)
	Expect(info.Size()).To(BeNumerically(">", 0), "expected non-empty file %s", path)
}

func expectFileMissing(path string) {
	GinkgoHelper()

	_, err := os.Stat(path)
	Expect(errors.Is(err, fs.ErrNotExist)).To(BeTrue(), "expected %s not to exist, got err: %v", path, err)
}

func expectFlatcRejectsSchema(flatcBin, workDir string, tc flatcRejectionCase) {
	GinkgoHelper()

	schemaDir := filepath.Join(workDir, "schemas")
	goOutDir := filepath.Join(workDir, "gen-go")
	pyOutDir := filepath.Join(workDir, "gen-py")
	Expect(os.MkdirAll(schemaDir, 0o755)).To(Succeed())
	Expect(os.MkdirAll(goOutDir, 0o755)).To(Succeed())
	Expect(os.MkdirAll(pyOutDir, 0o755)).To(Succeed())

	schemaPath := filepath.Join(schemaDir, tc.schemaName+".fbs")
	Expect(os.WriteFile(schemaPath, []byte(tc.content), 0o600)).To(Succeed())

	goOut, goErr := compileSchemaForGo(flatcBin, schemaDir, goOutDir, schemaPath)
	Expect(goErr).To(
		HaveOccurred(),
		"expected flatc --go to reject %s, output:\n%s",
		tc.schemaName,
		goOut,
	)
	var goExitErr *exec.ExitError
	Expect(errors.As(goErr, &goExitErr)).To(
		BeTrue(),
		"expected flatc --go exit error for %s, got: %v\noutput:\n%s",
		tc.schemaName,
		goErr,
		goOut,
	)
	for _, want := range tc.wantDiagnostics {
		Expect(goOut).To(
			ContainSubstring(want),
			"expected flatc --go diagnostic %q for %s, got:\n%s",
			want,
			tc.schemaName,
			goOut,
		)
	}
	expectFileMissing(filepath.Join(goOutDir, flatcGoNamespace, tc.schemaName+".go"))

	pyOut, pyErr := compileSchemaForPython(flatcBin, schemaDir, pyOutDir, schemaPath)
	Expect(pyErr).To(
		HaveOccurred(),
		"expected flatc --python to reject %s, output:\n%s",
		tc.schemaName,
		pyOut,
	)
	var pyExitErr *exec.ExitError
	Expect(errors.As(pyErr, &pyExitErr)).To(
		BeTrue(),
		"expected flatc --python exit error for %s, got: %v\noutput:\n%s",
		tc.schemaName,
		pyErr,
		pyOut,
	)
	for _, want := range tc.wantDiagnostics {
		Expect(pyOut).To(
			ContainSubstring(want),
			"expected flatc --python diagnostic %q for %s, got:\n%s",
			want,
			tc.schemaName,
			pyOut,
		)
	}
	expectFileMissing(filepath.Join(pyOutDir, "FlatData", tc.schemaName+".py"))
}

var _ = Describe("flatc schema compilation", Label("flatc"), func() {
	var (
		flatcBin string
		tmpDir   string
	)

	BeforeEach(func() {
		flatcBin = resolveFlatcBinary()

		var err error
		tmpDir, err = os.MkdirTemp("", "unflatd-flatc-test-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		if tmpDir != "" {
			Expect(os.RemoveAll(tmpDir)).To(Succeed())
		}
	})

	It("compiles all CLI-generated schemas to Go and Python and builds every generated Go enum", func() {
		schemaDir := filepath.Join(tmpDir, "schemas")
		goOutDir := filepath.Join(tmpDir, "gen-go")
		pyOutDir := filepath.Join(tmpDir, "gen-py")
		goBuildDir := filepath.Join(tmpDir, "go-build")

		Expect(os.MkdirAll(goOutDir, 0o755)).To(Succeed())
		Expect(os.MkdirAll(pyOutDir, 0o755)).To(Succeed())
		Expect(os.MkdirAll(goBuildDir, 0o755)).To(Succeed())

		inputDir := filepath.Join("testdata", "compile", "input")
		Expect(runDecompileCLI("-i", inputDir, "-o", schemaDir)).To(Succeed())

		entries, err := os.ReadDir(schemaDir)
		Expect(err).NotTo(HaveOccurred())

		fbsFiles := make([]string, 0, len(entries))
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".fbs") {
				fbsFiles = append(fbsFiles, entry.Name())
			}
		}
		slices.Sort(fbsFiles)
		Expect(fbsFiles).To(Equal([]string{
			"CompileBundle.fbs",
			"RemoteCategory.fbs",
			"SignedFlag.fbs",
			"UnsignedMask.fbs",
		}))

		for _, name := range fbsFiles {
			schemaPath := filepath.Join(schemaDir, name)

			goOut, goErr := compileSchemaForGo(flatcBin, schemaDir, goOutDir, schemaPath)
			Expect(goErr).NotTo(HaveOccurred(), "flatc --go failed for %s:\n%s", name, goOut)

			pyOut, pyErr := compileSchemaForPython(flatcBin, schemaDir, pyOutDir, schemaPath)
			Expect(pyErr).NotTo(HaveOccurred(), "flatc --python failed for %s:\n%s", name, pyOut)
		}

		tableNames := []string{"CompileBundle"}
		enumNames := []string{"RemoteCategory", "SignedFlag", "UnsignedMask"}

		for _, name := range tableNames {
			expectNonEmptyFile(filepath.Join(goOutDir, flatcGoNamespace, name+".go"))
			expectNonEmptyFile(filepath.Join(pyOutDir, "FlatData", name+".py"))
		}

		initTempGoModule(goOutDir)
		for _, name := range enumNames {
			goEnumPath := filepath.Join(goOutDir, flatcGoNamespace, name+".go")
			expectNonEmptyFile(goEnumPath)
			expectNonEmptyFile(filepath.Join(pyOutDir, "FlatData", name+".py"))

			buildOut, buildErr := buildGeneratedGoEnum(goOutDir, goBuildDir, goEnumPath)
			Expect(buildErr).NotTo(HaveOccurred(), "go build failed for %s:\n%s", goEnumPath, buildOut)
		}
	})

	It("rejects a signed byte enum containing 255 in flatc", func() {
		expectFlatcRejectsSchema(flatcBin, tmpDir, flatcRejectionCase{
			schemaName: "BadSignedByte",
			content: strings.Join([]string{
				"namespace FlatData;",
				"",
				"enum BadSignedByte: byte {",
				"    Zero = 0,",
				"    Overflow = 255,",
				"}",
			}, "\n"),
			wantDiagnostics: []string{
				"enum value does not fit",
				"255",
			},
		})
	})

	It("rejects duplicate minimum -1 enum values in flatc", func() {
		expectFlatcRejectsSchema(flatcBin, tmpDir, flatcRejectionCase{
			schemaName: "BadDuplicateMin",
			content: strings.Join([]string{
				"namespace FlatData;",
				"",
				"enum BadDuplicateMin: byte {",
				"    Unknown = -1,",
				"    Invalid = -1,",
				"    Zero = 0,",
				"}",
			}, "\n"),
			wantDiagnostics: []string{
				"all enum values must be unique",
				"-1",
			},
		})
	})

	It("catches non-minimum duplicate enum values during Go build even when flatc accepts them", func() {
		schemaDir := filepath.Join(tmpDir, "schemas")
		goOutDir := filepath.Join(tmpDir, "gen-go")
		goBuildDir := filepath.Join(tmpDir, "go-build")

		Expect(os.MkdirAll(schemaDir, 0o755)).To(Succeed())
		Expect(os.MkdirAll(goOutDir, 0o755)).To(Succeed())
		Expect(os.MkdirAll(goBuildDir, 0o755)).To(Succeed())

		schemaPath := filepath.Join(schemaDir, "BadDuplicateGo.fbs")
		schemaContent := strings.Join([]string{
			"namespace FlatData;",
			"",
			"enum BadDuplicateGo: int {",
			"    Zero = 0,",
			"    Wind = 3,",
			"    End = 3,",
			"}",
		}, "\n")
		Expect(os.WriteFile(schemaPath, []byte(schemaContent), 0o600)).To(Succeed())

		goOut, goErr := compileSchemaForGo(flatcBin, schemaDir, goOutDir, schemaPath)
		Expect(goErr).NotTo(HaveOccurred(), "expected flatc --go to accept duplicate 3, got:\n%s", goOut)

		enumGoPath := filepath.Join(goOutDir, flatcGoNamespace, "BadDuplicateGo.go")
		expectNonEmptyFile(enumGoPath)

		initTempGoModule(goOutDir)
		buildOut, buildErr := buildGeneratedGoEnum(goOutDir, goBuildDir, enumGoPath)
		Expect(buildErr).To(
			HaveOccurred(),
			"expected go build to reject duplicate enum map key, output:\n%s",
			buildOut,
		)
		var exitErr *exec.ExitError
		Expect(errors.As(buildErr, &exitErr)).To(
			BeTrue(),
			"expected go build exit error, got: %v\noutput:\n%s",
			buildErr,
			buildOut,
		)
		Expect(buildOut).To(ContainSubstring("duplicate key"), "unexpected go build output:\n%s", buildOut)
	})
})
