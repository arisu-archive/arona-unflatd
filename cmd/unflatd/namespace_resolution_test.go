package unflatd_test

import (
	"cmp"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd"
)

func writeSourceFiles(root string, files map[string]string) {
	for rel, content := range files {
		fullPath := filepath.Join(root, filepath.FromSlash(rel))
		Expect(os.MkdirAll(filepath.Dir(fullPath), 0o755)).To(Succeed())
		Expect(os.WriteFile(fullPath, []byte(content), 0o600)).To(Succeed())
	}
}

func runDecompile(inputDir, outputDir, namespace string) error {
	logger := slog.New(slog.DiscardHandler)
	command := unflatd.NewCommand(logger)
	cobraCmd := command.Command()
	cobraCmd.SetContext(context.Background())
	Expect(cobraCmd.Flags().Set("input", inputDir)).To(Succeed())
	Expect(cobraCmd.Flags().Set("output", outputDir)).To(Succeed())
	Expect(cobraCmd.Flags().Set("namespace", namespace)).To(Succeed())
	return command.Execute(cobraCmd, nil)
}

func readDirSchemas(outputDir string) map[string]string {
	entries, err := os.ReadDir(outputDir)
	Expect(err).NotTo(HaveOccurred())

	result := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(outputDir, entry.Name()))
		Expect(readErr).NotTo(HaveOccurred())
		result[entry.Name()] = string(data)
	}
	return result
}

func stripDiagnosticPaths(msg, inputDir string, files map[string]string) string {
	paths := make([]string, 0, len(files)+1)
	for rel := range files {
		paths = append(paths, filepath.Join(inputDir, filepath.FromSlash(rel)))
	}
	paths = append(paths, inputDir)
	slices.SortFunc(paths, func(a, b string) int {
		return cmp.Compare(len(b), len(a))
	})

	sanitized := msg
	for _, p := range paths {
		sanitized = strings.ReplaceAll(sanitized, strconv.Quote(p), `"<path>"`)
		sanitized = strings.ReplaceAll(sanitized, p, "<path>")
	}
	return sanitized
}

const (
	domainCategoryCS = `namespace Domain;
public enum Category : int {
	Zero = 0,
	Primary = 7
}
`
	otherCategoryCS = `namespace Other;
public enum Category : int {
	Zero = 0,
	Secondary = 8
}
`
)

var _ = Describe("Namespace resolution", func() {
	var (
		tmpDir    string
		inputDir  string
		outputDir string
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "unflatd-ns-test-*")
		Expect(err).NotTo(HaveOccurred())

		inputDir = filepath.Join(tmpDir, "input")
		outputDir = filepath.Join(tmpDir, "output")
		Expect(os.MkdirAll(inputDir, 0o755)).To(Succeed())
	})

	AfterEach(func() {
		_ = os.RemoveAll(tmpDir)
	})

	It("prefers local declaration over an imported distractor regardless of file order", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"z/Category.cs": otherCategoryCS,
			"Container.cs": `using Other;
namespace Domain;
public struct Container : IFlatbufferObject {
	public Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Category kind) { }
}
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Domain")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(2))
		Expect(schemas["Category.fbs"]).To(ContainSubstring("Primary = 7,"))
		Expect(schemas["Category.fbs"]).NotTo(ContainSubstring("Secondary = 8,"))
		Expect(schemas["Container.fbs"]).To(ContainSubstring(`include "Category.fbs";`))
		Expect(schemas["Container.fbs"]).To(ContainSubstring("kind: Category;"))
	})

	It("produces identical schemas when competing file paths are swapped", func() {
		firstIn := filepath.Join(tmpDir, "first-in")
		firstOut := filepath.Join(tmpDir, "first-out")
		secondIn := filepath.Join(tmpDir, "second-in")
		secondOut := filepath.Join(tmpDir, "second-out")

		consumerCS := `using Domain;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Category kind) { }
}
`
		writeSourceFiles(firstIn, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"z/Category.cs": otherCategoryCS,
			"Container.cs":  consumerCS,
		})
		writeSourceFiles(secondIn, map[string]string{
			"z/Category.cs": domainCategoryCS,
			"a/Category.cs": otherCategoryCS,
			"Container.cs":  consumerCS,
		})

		Expect(runDecompile(firstIn, firstOut, "Consumer")).To(Succeed())
		Expect(runDecompile(secondIn, secondOut, "Consumer")).To(Succeed())

		firstSchemas := readDirSchemas(firstOut)
		secondSchemas := readDirSchemas(secondOut)
		Expect(firstSchemas).To(Equal(secondSchemas))
		Expect(firstSchemas["Category.fbs"]).To(ContainSubstring("Primary = 7,"))
		Expect(firstSchemas["Category.fbs"]).To(ContainSubstring("namespace Consumer;"))
	})

	It("resolves explicit qualified, nullable, global::, and vector references over distractors", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"z/Category.cs": otherCategoryCS,
			"Container.cs": `using Other;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public Domain.Category Direct { get; }
	public Nullable<Domain.Category> Wrapped { get; }
	public global::Domain.Category GlobalRef { get; }
	public int ItemsLength { get; }
	public Domain.Category Items(int index) { return default; }
	public static void AddDirect(FlatBufferBuilder builder, Domain.Category v) { }
	public static void AddWrapped(FlatBufferBuilder builder, Nullable<Domain.Category> v) { }
	public static void AddGlobalRef(FlatBufferBuilder builder, global::Domain.Category v) { }
	public static void StartItemsVector(FlatBufferBuilder builder, int count) { }
	public static void CreateItemsVector(FlatBufferBuilder builder, Domain.Category[] data) { }
}
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(2))
		Expect(schemas["Category.fbs"]).To(ContainSubstring("Primary = 7,"))
		Expect(schemas["Container.fbs"]).To(ContainSubstring(`include "Category.fbs";`))
		Expect(schemas["Container.fbs"]).To(ContainSubstring("direct: Category;"))
		Expect(schemas["Container.fbs"]).To(ContainSubstring("wrapped: Category;"))
		Expect(schemas["Container.fbs"]).To(ContainSubstring("global_ref: Category;"))
		Expect(schemas["Container.fbs"]).To(ContainSubstring("items: [Category];"))
	})

	It("resolves using directives, aliases, namespace-scoped usings, and ignores using static", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"z/Category.cs": otherCategoryCS,
			"AliasHolder.cs": `using static Other.Category;
using Cat = Domain.Category;
using Dom = Domain;
namespace Consumer {
	using Domain;
	using Domain;
	public struct Container : IFlatbufferObject {
		public Category Bare { get; }
		public Cat Aliased { get; }
		public Dom.Category NsAliased { get; }
		public static void AddBare(FlatBufferBuilder builder, Category v) { }
		public static void AddAliased(FlatBufferBuilder builder, Cat v) { }
		public static void AddNsAliased(FlatBufferBuilder builder, Dom.Category v) { }
	}
}
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(2))
		Expect(schemas["Category.fbs"]).To(ContainSubstring("Primary = 7,"))
		Expect(schemas["AliasHolder.fbs"]).To(ContainSubstring("bare: Category;"))
		Expect(schemas["AliasHolder.fbs"]).To(ContainSubstring("aliased: Category;"))
		Expect(schemas["AliasHolder.fbs"]).To(ContainSubstring("ns_aliased: Category;"))
	})

	It("resolves parent enclosing namespace declarations without explicit using", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": `namespace Company.Shared;
public enum Category : int {
	Zero = 0,
	Enclosing = 11
}
`,
			"z/Category.cs": otherCategoryCS,
			"Container.cs": `using Other;
namespace Company.Shared.Sub;
public struct Container : IFlatbufferObject {
	public Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Category kind) { }
}
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Company.Shared.Sub")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(2))
		Expect(schemas["Category.fbs"]).To(ContainSubstring("Enclosing = 11,"))
		Expect(schemas["Category.fbs"]).NotTo(ContainSubstring("Secondary = 8,"))
	})

	It("retains transitive foreign types and global-namespace types while ignoring unrelated duplicates", func() {
		writeSourceFiles(inputDir, map[string]string{
			"Root.cs": `using Mid;
namespace Consumer;
public struct Root : IFlatbufferObject {
	public MidTable? Middle { get; }
	public static void AddMiddle(FlatBufferBuilder builder, Offset<MidTable> v) { }
}
`,
			"mid/MidTable.cs": `using Leaf;
namespace Mid;
public struct MidTable : IFlatbufferObject {
	public LeafEnum Kind { get; }
	public GlobalPoint? Pos { get; }
	public static void AddKind(FlatBufferBuilder builder, LeafEnum v) { }
	public static void AddPos(FlatBufferBuilder builder, Offset<GlobalPoint> v) { }
}
`,
			"leaf/LeafEnum.cs": `namespace Leaf;
public enum LeafEnum : int {
	None = 0,
	RealLeaf = 42
}
`,
			"zz_distractor/LeafEnum.cs": `namespace Distractor;
public enum LeafEnum : int {
	None = 0,
	WrongLeaf = 99
}
`,
			"GlobalPoint.cs": `public struct GlobalPoint : IFlatbufferObject {
	public float X { get; }
	public static void AddX(FlatBufferBuilder builder, float x) { }
}
`,
			"unrelated/dup1/Broken.cs": `using MissingA;
using MissingB;
namespace UnrelatedOne;
public struct Broken : IFlatbufferObject {
	public NonExistentType Bad { get; }
	public static void AddBad(FlatBufferBuilder builder, NonExistentType v) { }
}
`,
			"unrelated/dup2/Broken.cs": `namespace UnrelatedTwo;
public enum Broken : int { Zero = 0 }
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(4))
		Expect(schemas).To(HaveKey("Root.fbs"))
		Expect(schemas).To(HaveKey("MidTable.fbs"))
		Expect(schemas).To(HaveKey("LeafEnum.fbs"))
		Expect(schemas).To(HaveKey("GlobalPoint.fbs"))
		Expect(schemas["Root.fbs"]).To(ContainSubstring(`include "MidTable.fbs";`))
		Expect(schemas["MidTable.fbs"]).To(ContainSubstring(`include "GlobalPoint.fbs";`))
		Expect(schemas["MidTable.fbs"]).To(ContainSubstring(`include "LeafEnum.fbs";`))
		Expect(schemas["LeafEnum.fbs"]).To(ContainSubstring("RealLeaf = 42,"))
		Expect(schemas["LeafEnum.fbs"]).NotTo(ContainSubstring("WrongLeaf = 99,"))
		Expect(schemas["LeafEnum.fbs"]).To(ContainSubstring("namespace Consumer;"))
		Expect(schemas["GlobalPoint.fbs"]).To(ContainSubstring("namespace Consumer;"))
	})

	It("preserves same-file definitions and self-references without self-includes", func() {
		writeSourceFiles(inputDir, map[string]string{
			"Bundle.cs": `namespace Consumer;
public enum LocalStatus : int {
	None = 0,
	Active = 1
}
public struct Bundle : IFlatbufferObject {
	public LocalStatus Status { get; }
	public Bundle? Next { get; }
	public static void AddStatus(FlatBufferBuilder builder, LocalStatus v) { }
	public static void AddNext(FlatBufferBuilder builder, Offset<Bundle> v) { }
}
`,
			"Referrer.cs": `namespace Consumer;
public struct Referrer : IFlatbufferObject {
	public LocalStatus Status { get; }
	public static void AddStatus(FlatBufferBuilder builder, LocalStatus v) { }
}
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(2))
		Expect(schemas["Bundle.fbs"]).NotTo(ContainSubstring("include "))
		Expect(schemas["Bundle.fbs"]).To(ContainSubstring("status: LocalStatus;"))
		Expect(schemas["Bundle.fbs"]).To(ContainSubstring("next: Bundle;"))
		Expect(schemas["Referrer.fbs"]).To(ContainSubstring(`include "Bundle.fbs";`))
		Expect(schemas["Referrer.fbs"]).To(ContainSubstring("status: LocalStatus;"))
	})

	It("fails on ambiguous using imports in reachable output", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"z/Category.cs": otherCategoryCS,
			"Container.cs": `using Domain;
using Other;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Category kind) { }
}
`,
		})

		err := runDecompile(inputDir, outputDir, "Consumer")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("ambiguous"))
		Expect(readDirSchemas(outputDir)).To(BeEmpty())
	})

	It("fails when two declarations exist in the same namespace for a reachable reference", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"b/Category.cs": `namespace Domain;
public enum Category : int {
	Zero = 0,
	Duplicate = 9
}
`,
			"Container.cs": `using Domain;
namespace Consumer;
public struct Container : IFlatbufferObject {
	public Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Category kind) { }
}
`,
		})

		err := runDecompile(inputDir, outputDir, "Consumer")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("ambiguous"))
		Expect(readDirSchemas(outputDir)).To(BeEmpty())
	})

	It("fails on unresolved references in transitive foreign types without emitting partial schemas", func() {
		writeSourceFiles(inputDir, map[string]string{
			"Root.cs": `using Mid;
namespace Consumer;
public struct Root : IFlatbufferObject {
	public MidTable? Middle { get; }
	public static void AddMiddle(FlatBufferBuilder builder, Offset<MidTable> v) { }
}
`,
			"MidTable.cs": `namespace Mid;
public struct MidTable : IFlatbufferObject {
	public MissingLeaf Leaf { get; }
	public static void AddLeaf(FlatBufferBuilder builder, MissingLeaf v) { }
}
`,
		})

		err := runDecompile(inputDir, outputDir, "Consumer")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("unresolved"))
		Expect(readDirSchemas(outputDir)).To(BeEmpty())
	})

	It("fails on unresolved qualified or unimported references in reachable output", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Category kind) { }
}
`,
		})

		err := runDecompile(inputDir, outputDir, "Consumer")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("unresolved"))
	})

	It("fails when two distinct reachable types collide on output file or flattened type name", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Category.cs": domainCategoryCS,
			"z/Category.cs": otherCategoryCS,
			"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Domain.Category First { get; }
	public Other.Category Second { get; }
	public static void AddFirst(FlatBufferBuilder builder, Domain.Category v) { }
	public static void AddSecond(FlatBufferBuilder builder, Other.Category v) { }
}
`,
		})

		err := runDecompile(inputDir, outputDir, "Consumer")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("collision"))
	})

	It("fails when two distinct reachable files have different filenames but collide on flattened type name", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/DomainCategory.cs": domainCategoryCS,
			"b/OtherCategory.cs":  otherCategoryCS,
			"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Domain.Category First { get; }
	public Other.Category Second { get; }
	public static void AddFirst(FlatBufferBuilder builder, Domain.Category v) { }
	public static void AddSecond(FlatBufferBuilder builder, Other.Category v) { }
}
`,
		})

		err := runDecompile(inputDir, outputDir, "Consumer")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("collision"))
	})

	It("fails when two distinct reachable files declare different types but collide on output filename", func() {
		writeSourceFiles(inputDir, map[string]string{
			"a/Shared.cs": `namespace Domain;
public enum AlphaKind : int { Zero = 0 }
`,
			"b/Shared.cs": `namespace Other;
public enum BetaKind : int { Zero = 0 }
`,
			"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Domain.AlphaKind First { get; }
	public Other.BetaKind Second { get; }
	public static void AddFirst(FlatBufferBuilder builder, Domain.AlphaKind v) { }
	public static void AddSecond(FlatBufferBuilder builder, Other.BetaKind v) { }
}
`,
		})

		err := runDecompile(inputDir, outputDir, "Consumer")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("collision"))
	})

	It("rejects case-aliasing output filenames on case-insensitive filesystems in both directory orders", func() {
		probeDir := filepath.Join(tmpDir, "fs-probe")
		Expect(os.MkdirAll(probeDir, 0o755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(probeDir, "ABC"), nil, 0o600)).To(Succeed())
		_, statErr := os.Stat(filepath.Join(probeDir, "abc"))
		isCaseInsensitive := statErr == nil

		for _, dirs := range [][2]string{{"a", "z"}, {"z", "a"}} {
			caseIn := filepath.Join(tmpDir, "case-in-"+dirs[0]+dirs[1])
			caseOut := filepath.Join(tmpDir, "case-out-"+dirs[0]+dirs[1])
			writeSourceFiles(caseIn, map[string]string{
				dirs[0] + "/UIState.cs": `namespace Client;
public enum UIState : int { Zero = 0, Ready = 7 }
`,
				dirs[1] + "/UiState.cs": `namespace Shared;
public enum UiState : int { Zero = 0, Active = 8 }
`,
				"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Client.UIState First { get; }
	public Shared.UiState Second { get; }
	public static void AddFirst(FlatBufferBuilder builder, Client.UIState v) { }
	public static void AddSecond(FlatBufferBuilder builder, Shared.UiState v) { }
}
`,
			})

			err := runDecompile(caseIn, caseOut, "Consumer")
			if isCaseInsensitive {
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("collision"))
				Expect(readDirSchemas(caseOut)).To(BeEmpty())
			} else {
				Expect(err).NotTo(HaveOccurred())
				schemas := readDirSchemas(caseOut)
				Expect(schemas).To(HaveLen(3))
				Expect(schemas["UIState.fbs"]).To(ContainSubstring("Ready = 7,"))
				Expect(schemas["UiState.fbs"]).To(ContainSubstring("Active = 8,"))
			}
		}

		// Ordinary distinct mixed-case names must still succeed in both orders.
		okIn := filepath.Join(tmpDir, "mixed-ok-in")
		okOut := filepath.Join(tmpDir, "mixed-ok-out")
		writeSourceFiles(okIn, map[string]string{
			"a/UIState.cs": `namespace Client;
public enum UIState : int { Zero = 0, Ready = 7 }
`,
			"z/Another.cs": `namespace Shared;
public enum Another : int { Zero = 0, Active = 8 }
`,
			"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Client.UIState First { get; }
	public Shared.Another Second { get; }
	public static void AddFirst(FlatBufferBuilder builder, Client.UIState v) { }
	public static void AddSecond(FlatBufferBuilder builder, Shared.Another v) { }
}
`,
		})
		Expect(runDecompile(okIn, okOut, "Consumer")).To(Succeed())
		okSchemas := readDirSchemas(okOut)
		Expect(okSchemas).To(HaveLen(3))
		Expect(okSchemas["UIState.fbs"]).To(ContainSubstring("Ready = 7,"))
		Expect(okSchemas["Another.fbs"]).To(ContainSubstring("Active = 8,"))
	})

	It("rejects missing members in the nearest bound namespace for qualified, aliased, and nested-using refs", func() {
		baseFiles := map[string]string{
			"z/Category.cs": domainCategoryCS,
			"z/SubCategory.cs": `namespace Domain.Sub;
public enum SubCategory : int { Zero = 0, OuterSub = 13 }
`,
			"near/Other.cs": `namespace Consumer.Domain;
public enum Other : int { Zero = 0, Local = 11 }
`,
		}

		cases := []struct {
			name      string
			container string
		}{
			{
				name: "qualified-missing",
				container: `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Domain.Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Domain.Category v) { }
}
`,
			},
			{
				name: "qualified-alias-missing",
				container: `namespace Consumer;
using Scope = Domain;
public struct Container : IFlatbufferObject {
	public Scope.Category Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Scope.Category v) { }
}
`,
			},
			{
				name: "type-alias-missing",
				container: `namespace Consumer;
using Cat = Domain.Category;
public struct Container : IFlatbufferObject {
	public Cat Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Cat v) { }
}
`,
			},
			{
				name: "nested-using-missing",
				container: `namespace Consumer;
using Domain.Sub;
public struct Container : IFlatbufferObject {
	public SubCategory Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, SubCategory v) { }
}
`,
			},
		}

		for _, tc := range cases {
			caseIn := filepath.Join(tmpDir, tc.name+"-in")
			caseOut := filepath.Join(tmpDir, tc.name+"-out")
			writeSourceFiles(caseIn, baseFiles)
			writeSourceFiles(caseIn, map[string]string{"Container.cs": tc.container})

			err := runDecompile(caseIn, caseOut, "Consumer")
			Expect(err).To(HaveOccurred(), tc.name)
			Expect(err.Error()).To(ContainSubstring("unresolved"), tc.name)
			Expect(readDirSchemas(caseOut)).To(BeEmpty(), tc.name)
		}
	})

	It("resolves near members, global:: escapes, and outer fallback when nearest namespace is absent", func() {
		nearFiles := map[string]string{
			"z/Category.cs": domainCategoryCS,
			"z/SubCategory.cs": `namespace Domain.Sub;
public enum SubCategory : int { Zero = 0, OuterSub = 13 }
`,
			"near/Other.cs": `namespace Consumer.Domain;
public enum Other : int { Zero = 0, Local = 11 }
`,
			"near/Category.cs": `namespace Consumer.Domain;
public enum Category : int { Zero = 0, Real = 31 }
`,
			"near/SubCategory.cs": `namespace Consumer.Domain.Sub;
public enum SubCategory : int { Zero = 0, NearSub = 32 }
`,
		}

		// Near qualified, near namespace-scoped alias, and near nested using resolve to Consumer.Domain.*
		nearIn := filepath.Join(tmpDir, "near-ok-in")
		nearOut := filepath.Join(tmpDir, "near-ok-out")
		writeSourceFiles(nearIn, nearFiles)
		writeSourceFiles(nearIn, map[string]string{
			"Container.cs": `namespace Consumer;
using Scope = Domain;
using Domain.Sub;
public struct Container : IFlatbufferObject {
	public Domain.Category Direct { get; }
	public Scope.Category Aliased { get; }
	public SubCategory Nested { get; }
	public static void AddDirect(FlatBufferBuilder builder, Domain.Category v) { }
	public static void AddAliased(FlatBufferBuilder builder, Scope.Category v) { }
	public static void AddNested(FlatBufferBuilder builder, SubCategory v) { }
}
`,
		})
		Expect(runDecompile(nearIn, nearOut, "Consumer")).To(Succeed())
		nearSchemas := readDirSchemas(nearOut)
		Expect(nearSchemas["Category.fbs"]).To(ContainSubstring("Real = 31,"))
		Expect(nearSchemas["SubCategory.fbs"]).To(ContainSubstring("NearSub = 32,"))

		// Explicit global:: bypasses Consumer.Domain and resolves outer Domain.*
		globalIn := filepath.Join(tmpDir, "global-ok-in")
		globalOut := filepath.Join(tmpDir, "global-ok-out")
		writeSourceFiles(globalIn, map[string]string{
			"z/Category.cs": domainCategoryCS,
			"z/SubCategory.cs": `namespace Domain.Sub;
public enum SubCategory : int { Zero = 0, OuterSub = 13 }
`,
			"near/Other.cs": `namespace Consumer.Domain;
public enum Other : int { Zero = 0, Local = 11 }
`,
			"Container.cs": `namespace Consumer;
using global::Domain.Sub;
public struct Container : IFlatbufferObject {
	public global::Domain.Category Direct { get; }
	public SubCategory Nested { get; }
	public static void AddDirect(FlatBufferBuilder builder, global::Domain.Category v) { }
	public static void AddNested(FlatBufferBuilder builder, SubCategory v) { }
}
`,
		})
		Expect(runDecompile(globalIn, globalOut, "Consumer")).To(Succeed())
		globalSchemas := readDirSchemas(globalOut)
		Expect(globalSchemas["Category.fbs"]).To(ContainSubstring("Primary = 7,"))
		Expect(globalSchemas["SubCategory.fbs"]).To(ContainSubstring("OuterSub = 13,"))

		// When Consumer.Domain is absent, Scope = Domain and nested using fall back to outer Domain.
		fallbackIn := filepath.Join(tmpDir, "fallback-ok-in")
		fallbackOut := filepath.Join(tmpDir, "fallback-ok-out")
		writeSourceFiles(fallbackIn, map[string]string{
			"z/Category.cs": domainCategoryCS,
			"z/SubCategory.cs": `namespace Domain.Sub;
public enum SubCategory : int { Zero = 0, OuterSub = 13 }
`,
			"Container.cs": `namespace Consumer;
using Scope = Domain;
using Domain.Sub;
public struct Container : IFlatbufferObject {
	public Scope.Category Aliased { get; }
	public SubCategory Nested { get; }
	public static void AddAliased(FlatBufferBuilder builder, Scope.Category v) { }
	public static void AddNested(FlatBufferBuilder builder, SubCategory v) { }
}
`,
		})
		Expect(runDecompile(fallbackIn, fallbackOut, "Consumer")).To(Succeed())
		fallbackSchemas := readDirSchemas(fallbackOut)
		Expect(fallbackSchemas["Category.fbs"]).To(ContainSubstring("Primary = 7,"))
		Expect(fallbackSchemas["SubCategory.fbs"]).To(ContainSubstring("OuterSub = 13,"))
	})

	It("fails before writing output when a reachable file declares two same-named enums", func() {
		cases := []struct {
			name         string
			files        map[string]string
			errContains  string
			wantTypeDiag string
		}{
			{
				name: "target-dup-nested-enums",
				files: map[string]string{
					"Valid.cs": `namespace Consumer;
public enum ValidKind : int { Zero = 0, Ready = 1 }
`,
					"States.cs": `namespace Consumer;
public class A {
	public enum State : int { Alpha = 0, One = 1 }
}
public class B {
	public enum State : int { Beta = 2, Two = 3 }
}
`,
				},
				errContains:  "collision",
				wantTypeDiag: `collision for "State" in namespace "Consumer"`,
			},
			{
				name: "foreign-ref-dup-nested-enums",
				files: map[string]string{
					"foreign/States.cs": `namespace Foreign;
public class A {
	public enum State : int { Alpha = 0 }
}
public class B {
	public enum State : int { Beta = 1 }
}
`,
					"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Foreign.State Current { get; }
	public static void AddCurrent(FlatBufferBuilder builder, Foreign.State v) { }
}
`,
				},
				errContains: "ambiguous",
				wantTypeDiag: `ambiguous type reference "Foreign.State" matches: ` +
					`Foreign.State (<path>), Foreign.State (<path>)`,
			},
			{
				name: "foreign-sibling-dup-nested-enums",
				files: map[string]string{
					"foreign/Bundle.cs": `namespace Foreign;
public enum Helper : int { None = 0, Active = 1 }
public class A {
	public enum State : int { Alpha = 0 }
}
public class B {
	public enum State : int { Beta = 1 }
}
`,
					"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public Foreign.Helper Kind { get; }
	public static void AddKind(FlatBufferBuilder builder, Foreign.Helper v) { }
}
`,
				},
				errContains:  "collision",
				wantTypeDiag: `collision for "State" in namespace "Consumer"`,
			},
		}

		for _, tc := range cases {
			caseIn := filepath.Join(tmpDir, tc.name+"-in")
			caseOut := filepath.Join(tmpDir, tc.name+"-out")
			writeSourceFiles(caseIn, tc.files)

			err := runDecompile(caseIn, caseOut, "Consumer")
			Expect(err).To(HaveOccurred(), tc.name)
			sanitized := stripDiagnosticPaths(err.Error(), caseIn, tc.files)
			Expect(sanitized).To(ContainSubstring(tc.errContains), tc.name)
			Expect(sanitized).To(ContainSubstring(tc.wantTypeDiag), tc.name)
			Expect(sanitized).NotTo(ContainSubstring("enum:"), tc.name)
			Expect(sanitized).NotTo(ContainSubstring("#"), tc.name)
			Expect(readDirSchemas(caseOut)).To(BeEmpty(), tc.name)
		}
	})

	It("preserves verbatim enum spellings across qualified and nullable CLI resolution", func() {
		writeSourceFiles(inputDir, map[string]string{
			"Choice.cs": `namespace Kinds;
public enum @State { None = 0, Ready = 2 }
`,
			"Other.cs": `namespace Domain;
public enum @Kind : int { Zero = 0, Special = 5 }
`,
			"Plain.cs": `namespace Domain;
public enum Kind : int { Zero = 0, Plain = 1 }
`,
			"Use.cs": `namespace Consumer;
public struct Use : IFlatbufferObject {
	public Kinds.@State Current { get; }
	public Domain.@Kind? Optional { get; }
	public Domain.Kind Plain { get; }
	public static void AddCurrent(FlatBufferBuilder builder, Kinds.@State value) { }
	public static void AddOptional(FlatBufferBuilder builder, Domain.@Kind? value) { }
	public static void AddPlain(FlatBufferBuilder builder, Domain.Kind value) { }
}
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(4))
		Expect(schemas["Choice.fbs"]).To(ContainSubstring("Ready = 2,"))
		Expect(schemas["Other.fbs"]).To(ContainSubstring("Special = 5,"))
		Expect(schemas["Plain.fbs"]).To(ContainSubstring("Plain = 1,"))
		Expect(schemas["Use.fbs"]).To(ContainSubstring(`include "Choice.fbs";`))
		Expect(schemas["Use.fbs"]).To(ContainSubstring(`include "Other.fbs";`))
		Expect(schemas["Use.fbs"]).To(ContainSubstring(`include "Plain.fbs";`))
	})

	It("ignores unreferenced foreign files containing same-named enum declarations", func() {
		writeSourceFiles(inputDir, map[string]string{
			"Container.cs": `namespace Consumer;
public struct Container : IFlatbufferObject {
	public int Id { get; }
	public static void AddId(FlatBufferBuilder builder, int id) { }
}
`,
			"unrelated/DuplicateStates.cs": `namespace Unrelated;
public class A {
	public enum State : int { Alpha = 0 }
}
public class B {
	public enum State : int { Beta = 1 }
}
`,
		})

		Expect(runDecompile(inputDir, outputDir, "Consumer")).To(Succeed())

		schemas := readDirSchemas(outputDir)
		Expect(schemas).To(HaveLen(1))
		Expect(schemas).To(HaveKey("Container.fbs"))
		Expect(schemas).NotTo(HaveKey("DuplicateStates.fbs"))
	})
})
