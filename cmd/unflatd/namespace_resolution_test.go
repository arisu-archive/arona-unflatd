package unflatd_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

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
})
