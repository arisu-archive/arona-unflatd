package unflatd_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd"
)

func runDecompileCLI(args ...string) error {
	logger := slog.New(slog.DiscardHandler)
	command := unflatd.NewCommand(logger)
	cobraCmd := command.Command()
	cobraCmd.SetArgs(args)
	return cobraCmd.ExecuteContext(context.Background())
}

var _ = Describe("Foreign source enum identity", func() {
	var (
		tmpDir    string
		inputDir  string
		outputDir string
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "unflatd-source-enum-test-*")
		Expect(err).NotTo(HaveOccurred())

		inputDir = filepath.Join(tmpDir, "input")
		outputDir = filepath.Join(tmpDir, "output")
		Expect(os.MkdirAll(inputDir, 0o755)).To(Succeed())
	})

	AfterEach(func() {
		_ = os.RemoveAll(tmpDir)
	})

	It("distinguishes identical-value enums in different namespaces while keeping standalone output intact", func() {
		alphaEnum := `namespace Alpha.Catalog;
public enum SharedKind : int {
	None = 0,
	One = 1
}
`
		betaEnum := `namespace Beta.Catalog;
public enum SharedKind : int {
	None = 0,
	One = 1
}
`
		wantBody := strings.Join([]string{
			"namespace FlatData;",
			"",
			"enum SharedKind: int {",
			"    None = 0,",
			"    One = 1,",
			"}",
		}, "\n")

		for _, tc := range []struct {
			name       string
			usingNS    string
			wantOrigin string
		}{
			{name: "alpha", usingNS: "Alpha.Catalog", wantOrigin: "Alpha.Catalog.SharedKind"},
			{name: "beta", usingNS: "Beta.Catalog", wantOrigin: "Beta.Catalog.SharedKind"},
		} {
			caseIn := filepath.Join(tmpDir, tc.name+"-in")
			caseOut := filepath.Join(tmpDir, tc.name+"-out")
			writeSourceFiles(caseIn, map[string]string{
				"a/SharedKind.cs": alphaEnum,
				"z/SharedKind.cs": betaEnum,
				"Container.cs": "using " + tc.usingNS + ";\n" +
					`namespace FlatData;
public struct Container : IFlatbufferObject {
	public SharedKind Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, SharedKind v) { }
}
`,
			})

			// Omit --namespace to also verify the default FlatData standalone behavior.
			Expect(runDecompileCLI("-i", caseIn, "-o", caseOut)).To(Succeed(), tc.name)

			schemas := readDirSchemas(caseOut)
			Expect(schemas).To(HaveLen(2), tc.name)
			Expect(schemas["SharedKind.fbs"]).To(Equal(
				"// arona-unflatd: source-enum "+tc.wantOrigin+"\n"+wantBody,
			), tc.name)
			Expect(schemas["Container.fbs"]).NotTo(HavePrefix("// arona-unflatd:"), tc.name)
			Expect(schemas["Container.fbs"]).To(ContainSubstring(`include "SharedKind.fbs";`), tc.name)
			Expect(schemas["Container.fbs"]).To(ContainSubstring("namespace FlatData;"), tc.name)
			Expect(schemas["Container.fbs"]).To(ContainSubstring("kind: SharedKind;"), tc.name)
		}
	})

	It("marks foreign single-enum units while leaving local and global-namespace units unchanged", func() {
		writeSourceFiles(inputDir, map[string]string{
			"LocalEnum.cs": `namespace Consumer;
public enum LocalEnum : int {
	Zero = 0,
	Local = 1
}
`,
			"foreign/RemoteEnum.cs": `namespace Remote.Domain;
public enum RemoteEnum : int {
	Zero = 0,
	Remote = 2
}
`,
			"GlobalEnum.cs": `public enum GlobalEnum : int {
	Zero = 0,
	Global = 3
}
`,
			"Container.cs": `using Remote.Domain;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public LocalEnum Local { get; }
	public RemoteEnum Remote { get; }
	public GlobalEnum Global { get; }
	public static void AddLocal(FlatBufferBuilder builder, LocalEnum v) { }
	public static void AddRemote(FlatBufferBuilder builder, RemoteEnum v) { }
	public static void AddGlobal(FlatBufferBuilder builder, GlobalEnum v) { }
}
`,
		})

		Expect(runDecompileCLI("-i", inputDir, "-o", outputDir, "-n", "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(4))
		Expect(schemas["RemoteEnum.fbs"]).To(Equal(strings.Join([]string{
			"// arona-unflatd: source-enum Remote.Domain.RemoteEnum",
			"namespace Consumer;",
			"",
			"enum RemoteEnum: int {",
			"    Zero = 0,",
			"    Remote = 2,",
			"}",
		}, "\n")))
		Expect(schemas["LocalEnum.fbs"]).To(HavePrefix("namespace Consumer;\n"))
		Expect(schemas["GlobalEnum.fbs"]).To(HavePrefix("namespace Consumer;\n"))
		Expect(schemas["Container.fbs"]).To(HavePrefix(`include "GlobalEnum.fbs";` + "\n"))
	})

	It("uses the resolved C# declaration name rather than the source file stem or path", func() {
		writeSourceFiles(inputDir, map[string]string{
			"nested/dir/wrong_stem.cs": `namespace Examples.Catalog;
public enum ActualChoice : int {
	None = 0,
	Selected = 5
}
`,
			"Container.cs": `using Examples.Catalog;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public ActualChoice Pick { get; }
	public static void AddPick(FlatBufferBuilder builder, ActualChoice v) { }
}
`,
		})

		Expect(runDecompileCLI("-i", inputDir, "-o", outputDir, "-n", "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveKey("wrong_stem.fbs"))
		firstLine, body, found := strings.Cut(schemas["wrong_stem.fbs"], "\n")
		Expect(found).To(BeTrue())
		Expect(firstLine).To(Equal("// arona-unflatd: source-enum Examples.Catalog.ActualChoice"))
		markerValue, hasPrefix := strings.CutPrefix(firstLine, "// arona-unflatd: source-enum ")
		Expect(hasPrefix).To(BeTrue())
		Expect(markerValue).To(Equal("Examples.Catalog.ActualChoice"))
		Expect(markerValue).NotTo(ContainSubstring("wrong_stem"))
		Expect(markerValue).NotTo(ContainSubstring("/"))
		Expect(markerValue).NotTo(ContainSubstring("<"))
		Expect(markerValue).NotTo(ContainSubstring(">"))
		Expect(body).To(Equal(strings.Join([]string{
			"namespace Consumer;",
			"",
			"enum ActualChoice: int {",
			"    None = 0,",
			"    Selected = 5,",
			"}",
		}, "\n")))
		Expect(schemas["Container.fbs"]).To(ContainSubstring(`include "wrong_stem.fbs";`))
		Expect(schemas["Container.fbs"]).To(ContainSubstring("pick: ActualChoice;"))
	})

	It("emits the exact source-enum marker across using, qualified, global::, alias, and enclosing refs", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/UsingEnum.cs": `namespace Examples.UsingNS;
public enum UsingEnum : int { Zero = 0, Val = 1 }
`,
			"b/QualifiedEnum.cs": `namespace Examples.QualifiedNS;
public enum QualifiedEnum : int { Zero = 0, Val = 1 }
`,
			"c/GlobalQualifiedEnum.cs": `namespace Examples.GlobalNS;
public enum GlobalQualifiedEnum : int { Zero = 0, Val = 1 }
`,
			"d/TypeAliasEnum.cs": `namespace Examples.TypeAliasNS;
public enum TypeAliasEnum : int { Zero = 0, Val = 1 }
`,
			"e/NsAliasEnum.cs": `namespace Examples.NsAliasNS;
public enum NsAliasEnum : int { Zero = 0, Val = 1 }
`,
			"f/EnclosingEnum.cs": `namespace Company.Shared;
public enum EnclosingEnum : int { Zero = 0, Val = 1 }
`,
			"Container.cs": `using Examples.UsingNS;
using DirectAlias = Examples.TypeAliasNS.TypeAliasEnum;
using ScopeAlias = Examples.NsAliasNS;
namespace Company.Shared.Sub;
public struct Container : IFlatbufferObject {
	public UsingEnum First { get; }
	public Examples.QualifiedNS.QualifiedEnum Second { get; }
	public global::Examples.GlobalNS.GlobalQualifiedEnum Third { get; }
	public DirectAlias Fourth { get; }
	public ScopeAlias.NsAliasEnum Fifth { get; }
	public EnclosingEnum Sixth { get; }
	public static void AddFirst(FlatBufferBuilder builder, UsingEnum v) { }
	public static void AddSecond(FlatBufferBuilder builder, Examples.QualifiedNS.QualifiedEnum v) { }
	public static void AddThird(FlatBufferBuilder builder, global::Examples.GlobalNS.GlobalQualifiedEnum v) { }
	public static void AddFourth(FlatBufferBuilder builder, DirectAlias v) { }
	public static void AddFifth(FlatBufferBuilder builder, ScopeAlias.NsAliasEnum v) { }
	public static void AddSixth(FlatBufferBuilder builder, EnclosingEnum v) { }
}
`,
		})

		Expect(runDecompileCLI("-i", inputDir, "-o", outputDir, "-n", "Company.Shared.Sub")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(7))
		expectedMarkers := map[string]string{
			"UsingEnum.fbs":           "// arona-unflatd: source-enum Examples.UsingNS.UsingEnum\n",
			"QualifiedEnum.fbs":       "// arona-unflatd: source-enum Examples.QualifiedNS.QualifiedEnum\n",
			"GlobalQualifiedEnum.fbs": "// arona-unflatd: source-enum Examples.GlobalNS.GlobalQualifiedEnum\n",
			"TypeAliasEnum.fbs":       "// arona-unflatd: source-enum Examples.TypeAliasNS.TypeAliasEnum\n",
			"NsAliasEnum.fbs":         "// arona-unflatd: source-enum Examples.NsAliasNS.NsAliasEnum\n",
			"EnclosingEnum.fbs":       "// arona-unflatd: source-enum Company.Shared.EnclosingEnum\n",
		}
		for fileName, wantPrefix := range expectedMarkers {
			Expect(schemas[fileName]).To(HavePrefix(wantPrefix), fileName)
		}
		Expect(schemas["Container.fbs"]).NotTo(HavePrefix("// arona-unflatd:"))
	})

	It("marks transitively reached foreign single-enum units without marking intermediate foreign tables", func() {
		writeSourceFiles(inputDir, map[string]string{
			"Root.cs": `using Mid;
namespace Consumer;
public struct Root : IFlatbufferObject {
	public MidTable? Middle { get; }
	public static void AddMiddle(FlatBufferBuilder builder, Offset<MidTable> v) { }
}
`,
			"mid/MidTable.cs": `using Leaf.Deep;
namespace Mid;
public struct MidTable : IFlatbufferObject {
	public LeafEnum Kind { get; }
	public GlobalLeaf GlobalKind { get; }
	public static void AddKind(FlatBufferBuilder builder, LeafEnum v) { }
	public static void AddGlobalKind(FlatBufferBuilder builder, GlobalLeaf v) { }
}
`,
			"leaf/LeafEnum.cs": `namespace Leaf.Deep;
public enum LeafEnum : int {
	None = 0,
	Real = 42
}
`,
			"GlobalLeaf.cs": `public enum GlobalLeaf : int {
	None = 0,
	Real = 42
}
`,
		})

		Expect(runDecompileCLI("-i", inputDir, "-o", outputDir, "-n", "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(4))
		Expect(schemas["LeafEnum.fbs"]).To(HavePrefix("// arona-unflatd: source-enum Leaf.Deep.LeafEnum\n"))
		Expect(schemas["GlobalLeaf.fbs"]).To(HavePrefix("namespace Consumer;\n"))
		Expect(schemas["MidTable.fbs"]).NotTo(HavePrefix("// arona-unflatd:"))
		Expect(schemas["Root.fbs"]).NotTo(HavePrefix("// arona-unflatd:"))
	})

	It("omits the marker for foreign mixed-declaration and multi-enum files", func() {
		writeSourceFiles(inputDir, map[string]string{
			"foreign/MixedBundle.cs": `namespace Foreign.Mixed;
public enum BundleStatus : int {
	None = 0,
	Active = 1
}
public struct MixedBundle : IFlatbufferObject {
	public BundleStatus Status { get; }
	public static void AddStatus(FlatBufferBuilder builder, BundleStatus v) { }
}
`,
			"foreign/DualEnums.cs": `namespace Foreign.Dual;
public enum FirstDual : int {
	None = 0,
	One = 1
}
public enum SecondDual : int {
	None = 0,
	Two = 2
}
`,
			"Container.cs": `using Foreign.Mixed;
using Foreign.Dual;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public BundleStatus Status { get; }
	public FirstDual Dual { get; }
	public static void AddStatus(FlatBufferBuilder builder, BundleStatus v) { }
	public static void AddDual(FlatBufferBuilder builder, FirstDual v) { }
}
`,
		})

		Expect(runDecompileCLI("-i", inputDir, "-o", outputDir, "-n", "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(3))
		Expect(schemas["MixedBundle.fbs"]).To(HavePrefix("namespace Consumer;\n"))
		Expect(schemas["DualEnums.fbs"]).To(HavePrefix("namespace Consumer;\n"))
		Expect(schemas["Container.fbs"]).NotTo(HavePrefix("// arona-unflatd:"))
	})

	It("preserves unresolved and ambiguous type failures without writing partial output", func() {
		missingIn := filepath.Join(tmpDir, "missing-in")
		missingOut := filepath.Join(tmpDir, "missing-out")
		writeSourceFiles(missingIn, map[string]string{
			"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public MissingEnum Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, MissingEnum v) { }
}
`,
		})
		missingErr := runDecompileCLI("-i", missingIn, "-o", missingOut, "-n", "Consumer")
		Expect(missingErr).To(HaveOccurred())
		Expect(missingErr.Error()).To(ContainSubstring("unresolved"))
		Expect(readDirSchemas(missingOut)).To(BeEmpty())

		ambigIn := filepath.Join(tmpDir, "ambig-in")
		ambigOut := filepath.Join(tmpDir, "ambig-out")
		writeSourceFiles(ambigIn, map[string]string{
			"a/SharedKind.cs": `namespace Alpha;
public enum SharedKind : int { None = 0, Same = 1 }
`,
			"z/SharedKind.cs": `namespace Beta;
public enum SharedKind : int { None = 0, Same = 1 }
`,
			"Container.cs": `using Alpha;
using Beta;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public SharedKind Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, SharedKind v) { }
}
`,
		})
		ambigErr := runDecompileCLI("-i", ambigIn, "-o", ambigOut, "-n", "Consumer")
		Expect(ambigErr).To(HaveOccurred())
		Expect(ambigErr.Error()).To(ContainSubstring("ambiguous"))
		Expect(readDirSchemas(ambigOut)).To(BeEmpty())
	})

	It("produces deterministic output when input directory order is reversed", func() {
		alphaEnum := `namespace Alpha;
public enum SharedKind : int { None = 0, Same = 1 }
`
		betaEnum := `namespace Beta;
public enum SharedKind : int { None = 0, Same = 1 }
`
		containerCS := `using Beta;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public SharedKind Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, SharedKind v) { }
}
`

		firstIn := filepath.Join(tmpDir, "order-1-in")
		firstOut := filepath.Join(tmpDir, "order-1-out")
		secondIn := filepath.Join(tmpDir, "order-2-in")
		secondOut := filepath.Join(tmpDir, "order-2-out")

		writeSourceFiles(firstIn, map[string]string{
			"a/SharedKind.cs": alphaEnum,
			"z/SharedKind.cs": betaEnum,
			"Container.cs":    containerCS,
		})
		writeSourceFiles(secondIn, map[string]string{
			"z/SharedKind.cs": alphaEnum,
			"a/SharedKind.cs": betaEnum,
			"Container.cs":    containerCS,
		})

		Expect(runDecompileCLI("-i", firstIn, "-o", firstOut, "-n", "Consumer")).To(Succeed())
		Expect(runDecompileCLI("-i", secondIn, "-o", secondOut, "-n", "Consumer")).To(Succeed())

		firstSchemas := readDirSchemas(firstOut)
		secondSchemas := readDirSchemas(secondOut)
		Expect(firstSchemas).To(Equal(secondSchemas))
		Expect(firstSchemas["SharedKind.fbs"]).To(HavePrefix("// arona-unflatd: source-enum Beta.SharedKind\n"))
	})
})
