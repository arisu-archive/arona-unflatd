package recovery_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd/internal/recovery"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type recordedWarning struct {
	message string
	attrs   map[string]any
}

type warningRecorderHandler struct {
	mu       sync.Mutex
	warnings []recordedWarning
	onWarn   func(recordedWarning)
}

func (*warningRecorderHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (h *warningRecorderHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level != slog.LevelWarn {
		return nil
	}
	attrs := make(map[string]any, r.NumAttrs())
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	rec := recordedWarning{
		message: r.Message,
		attrs:   attrs,
	}
	h.mu.Lock()
	h.warnings = append(h.warnings, rec)
	cb := h.onWarn
	h.mu.Unlock()
	if cb != nil {
		cb(rec)
	}
	return nil
}

func (h *warningRecorderHandler) WithAttrs(_ []slog.Attr) slog.Handler {
	return h
}

func (h *warningRecorderHandler) WithGroup(_ string) slog.Handler {
	return h
}

func (h *warningRecorderHandler) snapshot() []recordedWarning {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]recordedWarning, len(h.warnings))
	copy(out, h.warnings)
	return out
}

var _ = Describe("Recovery", func() {
	var (
		tmpDir    string
		inputDir  string
		outputDir string
		logger    *slog.Logger
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "recovery-test-*")
		Expect(err).NotTo(HaveOccurred())

		inputDir = filepath.Join(tmpDir, "input")
		outputDir = filepath.Join(tmpDir, "output")
		Expect(os.MkdirAll(inputDir, 0o755)).To(Succeed())

		logger = slog.New(slog.DiscardHandler)
	})

	AfterEach(func() {
		_ = os.RemoveAll(tmpDir)
	})

	It("runs without Cobra using an explicit discard logger", func() {
		Expect(os.WriteFile(
			filepath.Join(inputDir, "Sample.cs"),
			[]byte("namespace FlatData;\npublic enum Sample : int { None = 0, Ready = 1 }\n"),
			0o600,
		)).To(Succeed())

		err := recovery.Run(context.Background(), recovery.Options{
			Input:     inputDir,
			Output:    outputDir,
			Namespace: "FlatData",
		}, logger)
		Expect(err).NotTo(HaveOccurred())

		content, err := os.ReadFile(filepath.Join(outputDir, "Sample.fbs"))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(content)).To(ContainSubstring("enum Sample: int"))
	})

	It("preserves existing schema files when resolution or collision validation fails", func() {
		Expect(os.MkdirAll(outputDir, 0o755)).To(Succeed())
		existingPath := filepath.Join(outputDir, "Container.fbs")
		const existingContent = "namespace Consumer;\ntable Container {\n    preserved: int;\n}\n"
		Expect(os.WriteFile(existingPath, []byte(existingContent), 0o600)).To(Succeed())

		Expect(os.MkdirAll(filepath.Join(inputDir, "a"), 0o755)).To(Succeed())
		Expect(os.MkdirAll(filepath.Join(inputDir, "b"), 0o755)).To(Succeed())
		Expect(os.WriteFile(
			filepath.Join(inputDir, "a", "Shared.cs"),
			[]byte("namespace Alpha;\npublic enum AlphaKind : int { Zero = 0 }\n"),
			0o600,
		)).To(Succeed())
		Expect(os.WriteFile(
			filepath.Join(inputDir, "b", "Shared.cs"),
			[]byte("namespace Beta;\npublic enum BetaKind : int { Zero = 0 }\n"),
			0o600,
		)).To(Succeed())
		Expect(os.WriteFile(
			filepath.Join(inputDir, "Container.cs"),
			[]byte(`namespace Consumer;
public struct Container : IFlatbufferObject {
	public Alpha.AlphaKind First { get; }
	public Beta.BetaKind Second { get; }
	public static void AddFirst(FlatBufferBuilder builder, Alpha.AlphaKind v) { }
	public static void AddSecond(FlatBufferBuilder builder, Beta.BetaKind v) { }
}
`),
			0o600,
		)).To(Succeed())

		err := recovery.Run(context.Background(), recovery.Options{
			Input:     inputDir,
			Output:    outputDir,
			Namespace: "Consumer",
		}, logger)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("collision"))

		got, readErr := os.ReadFile(existingPath)
		Expect(readErr).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(existingContent))
	})

	It("deduplicates reachable enum aliases with structured warnings and skips unreachable namespaces", func() {
		Expect(os.WriteFile(
			filepath.Join(inputDir, "DupEnum.cs"),
			[]byte(`namespace FlatData;
public enum DupEnum : int {
	First = 1,
	Wind = 3,
	End = 3,
	Alias = 3,
	None = 0
}
`),
			0o600,
		)).To(Succeed())
		Expect(os.WriteFile(
			filepath.Join(inputDir, "CleanEnum.cs"),
			[]byte("namespace FlatData;\npublic enum CleanEnum : int { Zero = 0, One = 1 }\n"),
			0o600,
		)).To(Succeed())
		Expect(os.WriteFile(
			filepath.Join(inputDir, "UnrelatedDup.cs"),
			[]byte("namespace Unrelated;\npublic enum UnrelatedDup : int { One = 1, AlsoOne = 1 }\n"),
			0o600,
		)).To(Succeed())

		recorder := &warningRecorderHandler{}
		err := recovery.Run(context.Background(), recovery.Options{
			Input:     inputDir,
			Output:    outputDir,
			Namespace: "FlatData",
		}, slog.New(recorder))
		Expect(err).NotTo(HaveOccurred())

		dupContent, readErr := os.ReadFile(filepath.Join(outputDir, "DupEnum.fbs"))
		Expect(readErr).NotTo(HaveOccurred())
		Expect(string(dupContent)).To(Equal(strings.Join([]string{
			"namespace FlatData;",
			"",
			"enum DupEnum: int {",
			"    None = 0,",
			"    First = 1,",
			"    Wind = 3,",
			"}",
		}, "\n")))

		warnings := recorder.snapshot()
		Expect(warnings).To(HaveLen(2))
		Expect(warnings[0].attrs["enum"]).To(Equal("DupEnum"))
		Expect(warnings[0].attrs["value"]).To(Equal(int64(3)))
		Expect(warnings[0].attrs["kept"]).To(Equal("Wind"))
		Expect(warnings[0].attrs["omitted"]).To(Equal("End"))
		Expect(warnings[1].attrs["enum"]).To(Equal("DupEnum"))
		Expect(warnings[1].attrs["value"]).To(Equal(int64(3)))
		Expect(warnings[1].attrs["kept"]).To(Equal("Wind"))
		Expect(warnings[1].attrs["omitted"]).To(Equal("Alias"))
	})

	It("does not emit enum alias warnings when collision validation fails", func() {
		Expect(os.MkdirAll(outputDir, 0o755)).To(Succeed())
		existingPath := filepath.Join(outputDir, "DupEnum.fbs")
		const existingContent = "namespace FlatData;\nenum Preserved: int {\n    Zero = 0,\n}\n"
		Expect(os.WriteFile(existingPath, []byte(existingContent), 0o600)).To(Succeed())

		Expect(os.WriteFile(
			filepath.Join(inputDir, "DupEnum.cs"),
			[]byte("namespace FlatData;\npublic enum DupEnum : sbyte { Unknown = -1, Invalid = -1, Ok = 0 }\n"),
			0o600,
		)).To(Succeed())
		Expect(os.WriteFile(
			filepath.Join(inputDir, "Colliding.cs"),
			[]byte(`namespace FlatData;
public class A { public enum State : int { Alpha = 0 } }
public class B { public enum State : int { Beta = 1 } }
`),
			0o600,
		)).To(Succeed())

		recorder := &warningRecorderHandler{}
		err := recovery.Run(context.Background(), recovery.Options{
			Input:     inputDir,
			Output:    outputDir,
			Namespace: "FlatData",
		}, slog.New(recorder))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("collision"))
		Expect(recorder.snapshot()).To(BeEmpty())

		got, readErr := os.ReadFile(existingPath)
		Expect(readErr).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(existingContent))
	})

	It("does not emit alias warnings for unattempted files after write failure or cancellation", func() {
		writeSources := func(dir string, files map[string]string) {
			Expect(os.MkdirAll(dir, 0o755)).To(Succeed())
			for name, body := range files {
				Expect(os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)).To(Succeed())
			}
		}
		omittedNames := func(recs []recordedWarning) []string {
			names := make([]string, 0, len(recs))
			for _, rec := range recs {
				name, ok := rec.attrs["omitted"].(string)
				Expect(ok).To(BeTrue())
				names = append(names, name)
			}
			return names
		}

		// First file has no enums and fails to write: no later enum warnings may fire.
		firstFailIn := filepath.Join(tmpDir, "first-fail-in")
		firstFailOut := filepath.Join(tmpDir, "first-fail-out")
		writeSources(firstFailIn, map[string]string{
			"A.cs": `namespace FlatData;
public struct A : IFlatbufferObject {
	public int Id { get; }
	public static void AddId(FlatBufferBuilder b, int v) { }
}
`,
			"B.cs": "namespace FlatData;\npublic enum EnumB : int { KeepB = 1, AlsoB = 1 }\n",
			"C.cs": "namespace FlatData;\npublic enum EnumC : int { KeepC = 2, AlsoC = 2 }\n",
		})
		Expect(os.MkdirAll(filepath.Join(firstFailOut, "A.fbs"), 0o755)).To(Succeed())

		firstRecorder := &warningRecorderHandler{}
		err := recovery.Run(context.Background(), recovery.Options{
			Input:     firstFailIn,
			Output:    firstFailOut,
			Namespace: "FlatData",
		}, slog.New(firstRecorder))
		Expect(err).To(HaveOccurred())
		Expect(firstRecorder.snapshot()).To(BeEmpty())
		_, statB := os.Stat(filepath.Join(firstFailOut, "B.fbs"))
		Expect(errors.Is(statB, fs.ErrNotExist)).To(BeTrue())

		abcSources := map[string]string{
			"A.cs": "namespace FlatData;\npublic enum EnumA : int { KeepA = 1, AlsoA = 1 }\n",
			"B.cs": "namespace FlatData;\npublic enum EnumB : int { KeepB = 2, AlsoB = 2 }\n",
			"C.cs": "namespace FlatData;\npublic enum EnumC : int { KeepC = 3, AlsoC = 3 }\n",
		}
		abcIn := filepath.Join(tmpDir, "abc-in")
		writeSources(abcIn, abcSources)

		// Write failure on B.fbs stops before C.fbs is processed or warned.
		midFailOut := filepath.Join(tmpDir, "mid-fail-out")
		Expect(os.MkdirAll(filepath.Join(midFailOut, "B.fbs"), 0o755)).To(Succeed())
		midRecorder := &warningRecorderHandler{}
		err = recovery.Run(context.Background(), recovery.Options{
			Input:     abcIn,
			Output:    midFailOut,
			Namespace: "FlatData",
		}, slog.New(midRecorder))
		Expect(err).To(HaveOccurred())
		Expect(omittedNames(midRecorder.snapshot())).To(Equal([]string{"AlsoA", "AlsoB"}))
		Expect(filepath.Join(midFailOut, "A.fbs")).To(BeARegularFile())
		_, statC := os.Stat(filepath.Join(midFailOut, "C.fbs"))
		Expect(errors.Is(statC, fs.ErrNotExist)).To(BeTrue())

		// Cancellation during A's warning stops before B.fbs and C.fbs are processed or warned.
		cancelOut := filepath.Join(tmpDir, "cancel-out")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		cancelRecorder := &warningRecorderHandler{
			onWarn: func(rec recordedWarning) {
				if rec.attrs["omitted"] == "AlsoA" {
					cancel()
				}
			},
		}
		err = recovery.Run(ctx, recovery.Options{
			Input:     abcIn,
			Output:    cancelOut,
			Namespace: "FlatData",
		}, slog.New(cancelRecorder))
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, context.Canceled)).To(BeTrue())
		Expect(omittedNames(cancelRecorder.snapshot())).To(Equal([]string{"AlsoA"}))
		Expect(filepath.Join(cancelOut, "A.fbs")).To(BeARegularFile())
		_, cancelStatB := os.Stat(filepath.Join(cancelOut, "B.fbs"))
		Expect(errors.Is(cancelStatB, fs.ErrNotExist)).To(BeTrue())
		_, cancelStatC := os.Stat(filepath.Join(cancelOut, "C.fbs"))
		Expect(errors.Is(cancelStatC, fs.ErrNotExist)).To(BeTrue())

		// Control: clean output directory emits all three warnings and writes all three files.
		okOut := filepath.Join(tmpDir, "ok-out")
		okRecorder := &warningRecorderHandler{}
		Expect(recovery.Run(context.Background(), recovery.Options{
			Input:     abcIn,
			Output:    okOut,
			Namespace: "FlatData",
		}, slog.New(okRecorder))).To(Succeed())
		Expect(omittedNames(okRecorder.snapshot())).To(Equal([]string{"AlsoA", "AlsoB", "AlsoC"}))
		Expect(filepath.Join(okOut, "A.fbs")).To(BeARegularFile())
		Expect(filepath.Join(okOut, "B.fbs")).To(BeARegularFile())
		Expect(filepath.Join(okOut, "C.fbs")).To(BeARegularFile())
	})
})
