package query_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/arisu-archive/arona-unflatd/pkg/parser/ast"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/query"
)

func TestParserCapturesUsingDirectives(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := `using System;
using FlatData;
using Cat = Domain.Category;
using GlobalCat = global::Domain.Category;
using static Other.StaticHelper;

namespace Consumer
{
	using Inner.Scope;

	public enum LocalEnum : int
	{
		None = 0
	}
}
`
	filePath := filepath.Join(dir, "Sample.cs")
	if err := os.WriteFile(filePath, []byte(src), 0o600); err != nil {
		t.Fatalf("write sample file: %v", err)
	}

	parser, err := query.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}

	info, err := parser.ProcessFile(context.Background(), filePath)
	if err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}

	if info.Namespace != "Consumer" {
		t.Fatalf("Namespace = %q, want %q", info.Namespace, "Consumer")
	}

	want := []ast.UsingInfo{
		{Target: "System", InScope: false},
		{Target: "FlatData", InScope: false},
		{Alias: "Cat", Target: "Domain.Category", InScope: false},
		{Alias: "GlobalCat", Target: "global::Domain.Category", InScope: false},
		{Target: "Inner.Scope", InScope: true},
	}

	if len(info.Usings) != len(want) {
		t.Fatalf("Usings = %+v, want %+v", info.Usings, want)
	}
	for i := range want {
		if info.Usings[i] != want[i] {
			t.Errorf("Usings[%d] = %+v, want %+v", i, info.Usings[i], want[i])
		}
	}
}

func TestParserCapturesFileScopedUsingDirectives(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := `using Outer;
namespace Consumer;
using Inner;

public enum LocalEnum : int { None = 0 }
`
	filePath := filepath.Join(dir, "FileScoped.cs")
	if err := os.WriteFile(filePath, []byte(src), 0o600); err != nil {
		t.Fatalf("write sample file: %v", err)
	}

	parser, err := query.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}

	info, err := parser.ProcessFile(context.Background(), filePath)
	if err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}

	want := []ast.UsingInfo{
		{Target: "Outer", InScope: false},
		{Target: "Inner", InScope: true},
	}
	if len(info.Usings) != len(want) {
		t.Fatalf("Usings = %+v, want %+v", info.Usings, want)
	}
	for i := range want {
		if info.Usings[i] != want[i] {
			t.Errorf("Usings[%d] = %+v, want %+v", i, info.Usings[i], want[i])
		}
	}
}

func TestParserIgnoresFollowingNonStructMembers(t *testing.T) {
	t.Parallel()

	src := `namespace FlatData;

public struct Order : IFlatbufferObject
{
	public int Id { get; }
	public static void AddId(FlatBufferBuilder builder, int id) {}
}

public class Cart
{
	public int Line { get; }
	public static void AddLine(FlatBufferBuilder builder, int line) {}
	public static void FinishOrderBuffer(FlatBufferBuilder builder, int offset) {}
}

public struct PlainHelper
{
	public int Extra { get; }
	public static void AddExtra(FlatBufferBuilder builder, int extra) {}
}

public record RecordHelper
{
	public int RecValue { get; }
	public static void AddRecValue(FlatBufferBuilder builder, int value) {}
}

public interface IHelper
{
	int InterfaceValue { get; }
	void AddInterfaceValue(FlatBufferBuilder builder, int value);
}
`
	info := parseSampleFile(t, "Order.cs", src)

	if len(info.Structs) != 1 {
		t.Fatalf("Structs = %v, want only Order", structNames(info))
	}
	order := requireStruct(t, info, "Order")
	assertFieldNames(t, order, []string{"Id"})
	assertMethodNames(t, order, []string{"AddId"})
	assertMethodParams(
		t,
		order.Methods["AddId"],
		[]string{"builder", "id"},
		[]string{"FlatBufferBuilder", "int"},
	)
}

func TestParserPreservesOuterMembersAcrossNestedTypes(t *testing.T) {
	t.Parallel()

	src := `namespace FlatData;

public struct Outer : IFlatbufferObject
{
	public int Before { get; }
	public static void AddBefore(FlatBufferBuilder builder, int before) {}

	public struct Inner : IFlatbufferObject
	{
		public int Inside { get; }
		public static void AddInside(FlatBufferBuilder builder, int inside) {}
	}

	public struct PlainNested
	{
		public int Hidden { get; }
		public static void AddHidden(FlatBufferBuilder builder, int hidden) {}
	}

	public class NestedHelper
	{
		public int ClassProp { get; }
		public static void AddClassProp(FlatBufferBuilder builder, int v) {}
	}

	public int After { get; }
	public static void AddAfter(FlatBufferBuilder builder, int after) {}
	public static void FinishOuterBuffer(FlatBufferBuilder builder, int offset) {}
}
`
	info := parseSampleFile(t, "Outer.cs", src)

	if len(info.Structs) != 2 {
		t.Fatalf("Structs = %v, want Outer and Inner", structNames(info))
	}

	outer := requireStruct(t, info, "Outer")
	assertFieldNames(t, outer, []string{"Before", "After"})
	assertMethodNames(t, outer, []string{"AddBefore", "AddAfter", "FinishOuterBuffer"})

	inner := requireStruct(t, info, "Inner")
	assertFieldNames(t, inner, []string{"Inside"})
	assertMethodNames(t, inner, []string{"AddInside"})
}

func TestParserMergesSameScopePartialStructs(t *testing.T) {
	t.Parallel()

	src := `namespace FlatData;

public partial struct Order : IFlatbufferObject
{
	public int Id { get; }
	public static void AddId(FlatBufferBuilder builder, int id) {}
}

public class Distractor
{
	public int Noise { get; }
	public static void AddNoise(FlatBufferBuilder builder, int noise) {}
}

public partial struct Order
{
	public int Count { get; }
	public static void AddCount(FlatBufferBuilder builder, int count) {}
	public static void FinishOrderBuffer(FlatBufferBuilder builder, int offset) {}
}

public class Wrapper
{
	public partial struct Order
	{
		public int Shadow { get; }
		public static void AddShadow(FlatBufferBuilder builder, int shadow) {}
	}
}
`
	info := parseSampleFile(t, "PartialOrder.cs", src)

	if len(info.Structs) != 1 {
		t.Fatalf("Structs = %v, want only Order", structNames(info))
	}
	order := requireStruct(t, info, "Order")
	assertFieldNames(t, order, []string{"Id", "Count"})
	assertMethodNames(t, order, []string{"AddId", "AddCount", "FinishOrderBuffer"})
}

func TestParserMergesPartialStructWhenBaseListAppearsLater(t *testing.T) {
	t.Parallel()

	src := `namespace FlatData
{
	public partial struct SplitOrder
	{
		public int First { get; }
		public static void AddFirst(FlatBufferBuilder builder, int first) {}
	}
}

namespace Other
{
	public partial struct SplitOrder
	{
		public int Foreign { get; }
		public static void AddForeign(FlatBufferBuilder builder, int foreign) {}
	}
}

namespace FlatData
{
	public partial struct SplitOrder : IFlatbufferObject
	{
		public int Second { get; }
		public static void AddSecond(FlatBufferBuilder builder, int second) {}
		public static void FinishSplitOrderBuffer(FlatBufferBuilder builder, int offset) {}
	}
}
`
	info := parseSampleFile(t, "SplitOrder.cs", src)

	if len(info.Structs) != 1 {
		t.Fatalf("Structs = %v, want only SplitOrder", structNames(info))
	}
	splitOrder := requireStruct(t, info, "SplitOrder")
	assertFieldNames(t, splitOrder, []string{"First", "Second"})
	assertMethodNames(t, splitOrder, []string{"AddFirst", "AddSecond", "FinishSplitOrderBuffer"})
}

func TestParserIsolatesNestedSameNameStructWithBaseList(t *testing.T) {
	t.Parallel()

	src := `namespace FlatData;
public interface ITag {}

public partial struct Order : IFlatbufferObject
{
	public int Id { get; }
	public static void AddId(FlatBufferBuilder builder, int id) {}
}

public class Wrapper
{
	public partial struct Order : ITag
	{
		public int Shadow { get; }
		public static void AddShadow(FlatBufferBuilder builder, int shadow) {}
		public static void FinishOrderBuffer(FlatBufferBuilder builder, int offset) {}
	}
}

public partial struct Order
{
	public int Count { get; }
	public static void AddCount(FlatBufferBuilder builder, int count) {}
}
`
	info := parseSampleFile(t, "ShadowOrder.cs", src)

	orders := structsByShortName(info, "Order")
	if len(orders) != 2 {
		t.Fatalf("Order entries = %d (all=%v), want 2 distinct owners", len(orders), structNames(info))
	}

	fbOrder := requireStructWithBase(t, orders, "IFlatbufferObject")
	assertFieldNames(t, fbOrder, []string{"Id", "Count"})
	assertMethodNames(t, fbOrder, []string{"AddId", "AddCount"})

	tagOrder := requireStructWithBase(t, orders, "ITag")
	assertFieldNames(t, tagOrder, []string{"Shadow"})
	assertMethodNames(t, tagOrder, []string{"AddShadow", "FinishOrderBuffer"})
}

func TestParserIsolatesNonPartialSameNameStructsInBothOrders(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "top-level before nested distractor",
			src: `namespace FlatData;
public struct Order : IFlatbufferObject
{
	public int Id { get; }
	public static void AddId(FlatBufferBuilder builder, int id) {}
}
public class Cart
{
	public struct Order : IDisposable
	{
		public int Noise { get; }
		public static void AddNoise(FlatBufferBuilder builder, int noise) {}
		public static void FinishOrderBuffer(FlatBufferBuilder builder, int offset) {}
	}
}
`,
		},
		{
			name: "nested distractor before top-level",
			src: `namespace FlatData;
public class Cart
{
	public struct Order : IDisposable
	{
		public int Noise { get; }
		public static void AddNoise(FlatBufferBuilder builder, int noise) {}
		public static void FinishOrderBuffer(FlatBufferBuilder builder, int offset) {}
	}
}
public struct Order : IFlatbufferObject
{
	public int Id { get; }
	public static void AddId(FlatBufferBuilder builder, int id) {}
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			info := parseSampleFile(t, "Order.cs", tc.src)
			orders := structsByShortName(info, "Order")
			if len(orders) != 2 {
				t.Fatalf("Order entries = %d (all=%v), want 2 distinct owners", len(orders), structNames(info))
			}

			fbOrder := requireStructWithBase(t, orders, "IFlatbufferObject")
			assertFieldNames(t, fbOrder, []string{"Id"})
			assertMethodNames(t, fbOrder, []string{"AddId"})

			dispOrder := requireStructWithBase(t, orders, "IDisposable")
			assertFieldNames(t, dispOrder, []string{"Noise"})
			assertMethodNames(t, dispOrder, []string{"AddNoise", "FinishOrderBuffer"})
		})
	}
}

func TestParserKeepsNormalizedShortNamesForSameNameFlatbufferStructs(t *testing.T) {
	t.Parallel()

	emptyOuter := `public struct Order : IFlatbufferObject
{
	public ByteBuffer ByteBuffer { get; }
	public void __init(int i, ByteBuffer buffer) {}
}
`
	nestedRoot := `public class Wrapper
{
	public struct Order : IFlatbufferObject
	{
		public ByteBuffer ByteBuffer { get; }
		public void __init(int i, ByteBuffer buffer) {}
		public int Count { get; }
		public static void AddCount(FlatBufferBuilder builder, int count) {}
		public static void FinishOrderBuffer(FlatBufferBuilder builder, int offset) {}
	}
}
`
	for _, tc := range []struct {
		name string
		src  string
	}{
		{name: "fieldless outer before nested", src: "namespace FlatData;\n" + emptyOuter + nestedRoot},
		{name: "nested before fieldless outer", src: "namespace FlatData;\n" + nestedRoot + emptyOuter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			info := parseSampleFile(t, "Order.cs", tc.src)
			orders := structsByShortName(info, "Order")
			if len(orders) != 2 {
				t.Fatalf("Order entries = %d (all=%v), want 2 distinct owners", len(orders), structNames(info))
			}

			withCount := requireStructWithField(t, orders, "Count")
			assertFieldNames(t, withCount, []string{"ByteBuffer", "Count"})
			assertMethodNames(t, withCount, []string{"__init", "AddCount", "FinishOrderBuffer"})

			fieldless := requireStructWithoutField(t, orders, "Count")
			assertFieldNames(t, fieldless, []string{"ByteBuffer"})
			assertMethodNames(t, fieldless, []string{"__init"})
		})
	}
}

func TestParserKeepsShortNameForTwoRecoverableSameNamePeers(t *testing.T) {
	t.Parallel()

	src := `namespace FlatData;

public struct Item : IFlatbufferObject
{
	public int OuterId { get; }
	public static void AddOuterId(FlatBufferBuilder builder, int v) {}
}

public class Wrapper
{
	public struct Item : IFlatbufferObject
	{
		public int InnerId { get; }
		public static void AddInnerId(FlatBufferBuilder builder, int v) {}
	}
}
`
	info := parseSampleFile(t, "Item.cs", src)

	items := structsByShortName(info, "Item")
	if len(items) != 2 {
		t.Fatalf("Item entries = %d (all=%v), want 2 distinct Item owners", len(items), structNames(info))
	}

	outer := requireStructWithField(t, items, "OuterId")
	assertFieldNames(t, outer, []string{"OuterId"})
	assertMethodNames(t, outer, []string{"AddOuterId"})

	inner := requireStructWithField(t, items, "InnerId")
	assertFieldNames(t, inner, []string{"InnerId"})
	assertMethodNames(t, inner, []string{"AddInnerId"})
}

func TestParserMergesEquivalentPartialIdentifierSpellings(t *testing.T) {
	t.Parallel()

	verbatimPart := `namespace @FlatData
{
	public partial struct @Order : ITag
	{
		public int Tag { get; }
		public static void AddTag(FlatBufferBuilder builder, int tag) {}
	}
}
`
	plainPart := `namespace FlatData
{
	public partial struct Order : IFlatbufferObject
	{
		public int Id { get; }
		public static void AddId(FlatBufferBuilder builder, int id) {}
		public static void FinishOrderBuffer(FlatBufferBuilder builder, int offset) {}
	}
}
`
	for _, tc := range []struct {
		name       string
		src        string
		wantFields []string
	}{
		{name: "verbatim before plain", src: verbatimPart + plainPart, wantFields: []string{"Tag", "Id"}},
		{name: "plain before verbatim", src: plainPart + verbatimPart, wantFields: []string{"Id", "Tag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			info := parseSampleFile(t, "VerbatimPartial.cs", tc.src)
			if info.Namespace != "FlatData" {
				t.Fatalf("Namespace = %q, want %q", info.Namespace, "FlatData")
			}
			if len(info.Structs) != 1 {
				t.Fatalf("Structs = %v, want single merged Order", structNames(info))
			}
			order := requireStruct(t, info, "Order")
			if order.Name != "Order" {
				t.Fatalf("order.Name = %q, want %q", order.Name, "Order")
			}
			assertFieldNames(t, order, tc.wantFields)
			assertMethodNames(t, order, []string{"AddTag", "AddId", "FinishOrderBuffer"})
		})
	}
}

func TestParserMergesPartialStructsAcrossCommentedNamespaces(t *testing.T) {
	t.Parallel()

	distractor := `namespace Other.Data
{
	public partial struct Entry
	{
		public int Foreign { get; }
		public static void AddForeign(FlatBufferBuilder builder, int foreign) {}
	}
}
`
	firstPart := func(ns string) string {
		return "namespace " + ns + `
{
	public partial struct Entry : IFlatbufferObject
	{
		public int Id { get; }
		public static void AddId(FlatBufferBuilder builder, int id) {}
	}
}
`
	}
	secondPart := func(ns string) string {
		return "namespace " + ns + `
{
	public class Outer
	{
		public partial struct Entry
		{
			public int Nested { get; }
			public static void AddNested(FlatBufferBuilder builder, int nested) {}
		}
	}

	public partial struct Entry
	{
		public int Value { get; }
		public static void AddValue(FlatBufferBuilder builder, int value) {}
		public static void FinishEntryBuffer(FlatBufferBuilder builder, int offset) {}
	}
}
`
	}

	for _, tc := range []struct {
		name    string
		firstNS string
		lastNS  string
	}{
		{name: "plain before commented", firstNS: "Flat.Data", lastNS: "Flat /* continued */ . Data"},
		{name: "commented before plain", firstNS: "Flat /* continued */ . Data", lastNS: "Flat.Data"},
		{name: "commented on both", firstNS: "Flat /* first */ . Data", lastNS: "Flat /* second */ . Data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			src := firstPart(tc.firstNS) + distractor + secondPart(tc.lastNS)
			info := parseSampleFile(t, "Entry.cs", src)
			if info.Namespace != "Flat.Data" {
				t.Fatalf("Namespace = %q, want %q", info.Namespace, "Flat.Data")
			}
			if len(info.Structs) != 1 {
				t.Fatalf("Structs = %v, want only Entry", structNames(info))
			}
			entry := requireStruct(t, info, "Entry")
			assertFieldNames(t, entry, []string{"Id", "Value"})
			assertMethodNames(t, entry, []string{"AddId", "AddValue", "FinishEntryBuffer"})
		})
	}
}

func TestParserUsesIndependentBuilderPerFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	firstPath := filepath.Join(dir, "First.cs")
	secondPath := filepath.Join(dir, "Second.cs")

	firstSrc := `using First.Space;
namespace Alpha;
public struct FirstStruct : IFlatbufferObject
{
	public int Id { get; }
	public static void AddId(FlatBufferBuilder builder, int id) {}
}
`
	secondSrc := `using Second.Space;
namespace Beta;
public class OnlyClass
{
	public int Ignored { get; }
	public static void AddIgnored(FlatBufferBuilder builder, int ignored) {}
}
`
	if err := os.WriteFile(firstPath, []byte(firstSrc), 0o600); err != nil {
		t.Fatalf("write first file: %v", err)
	}
	if err := os.WriteFile(secondPath, []byte(secondSrc), 0o600); err != nil {
		t.Fatalf("write second file: %v", err)
	}

	parser, err := query.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}

	firstInfo, err := parser.ProcessFile(context.Background(), firstPath)
	if err != nil {
		t.Fatalf("ProcessFile(first): %v", err)
	}
	secondInfo, err := parser.ProcessFile(context.Background(), secondPath)
	if err != nil {
		t.Fatalf("ProcessFile(second): %v", err)
	}

	if firstInfo.Namespace != "Alpha" || secondInfo.Namespace != "Beta" {
		t.Fatalf("namespaces = (%q, %q), want (Alpha, Beta)", firstInfo.Namespace, secondInfo.Namespace)
	}
	if len(firstInfo.Structs) != 1 || len(secondInfo.Structs) != 0 {
		t.Fatalf("struct counts = (%d, %d), want (1, 0)", len(firstInfo.Structs), len(secondInfo.Structs))
	}
	assertFieldNames(t, requireStruct(t, firstInfo, "FirstStruct"), []string{"Id"})
}

func TestParserPreservesSingleEnumOrderAndDefaultBaseType(t *testing.T) {
	t.Parallel()

	src := `namespace FlatData;

public enum DefaultOrder
{
	Wind = 3,
	End = 3,
	Zero = 0,
	Alpha = 3,
}

public enum SignedKind : sbyte
{
	Neg = -1,
	AliasNeg = -1,
	Min = -128,
}
`
	info := parseSampleFile(t, "Enums.cs", src)

	if len(info.Enums) != 2 {
		t.Fatalf("Enums = %v, want 2 enums", enumNames(info))
	}

	defaultOrder := requireEnum(t, info, "DefaultOrder")
	if defaultOrder.Name != "DefaultOrder" {
		t.Fatalf("defaultOrder.Name = %q, want %q", defaultOrder.Name, "DefaultOrder")
	}
	if defaultOrder.BaseType != "int" {
		t.Fatalf("defaultOrder.BaseType = %q, want %q", defaultOrder.BaseType, "int")
	}
	assertEnumMembers(t, defaultOrder, []string{"Wind", "End", "Zero", "Alpha"}, []string{"3", "3", "0", "3"})

	signedKind := requireEnum(t, info, "SignedKind")
	if signedKind.Name != "SignedKind" {
		t.Fatalf("signedKind.Name = %q, want %q", signedKind.Name, "SignedKind")
	}
	if signedKind.BaseType != "sbyte" {
		t.Fatalf("signedKind.BaseType = %q, want %q", signedKind.BaseType, "sbyte")
	}
	assertEnumMembers(t, signedKind, []string{"Neg", "AliasNeg", "Min"}, []string{"-1", "-1", "-128"})
}

func TestParserPreservesCapturedEnumSpelling(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"State", "@State"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			src := "namespace Kinds;\npublic enum " + name + " { None = 0, Ready = 2 }\n"
			info := parseSampleFile(t, "Choice.cs", src)
			if len(info.Enums) != 1 {
				t.Fatalf("Enums = %v, want 1 enum", enumNames(info))
			}

			got := requireEnum(t, info, name)
			if got.Name != name || got.BaseType != "int" {
				t.Fatalf("enum = %+v, want Name=%q BaseType=%q", got, name, "int")
			}
			assertEnumMembers(t, got, []string{"None", "Ready"}, []string{"0", "2"})
		})
	}

	t.Run("isolated duplicate verbatim enums", func(t *testing.T) {
		t.Parallel()

		src := `namespace Kinds;
public class A { public enum @State : int { Alpha = 0 } }
public class B { public enum @State : byte { Beta = 1 } }
`
		info := parseSampleFile(t, "DupVerbatim.cs", src)
		assertIsolatedEnums(
			t,
			info,
			"@State",
			expectedEnumDecl{"int", []string{"Alpha"}, []string{"0"}},
			expectedEnumDecl{"byte", []string{"Beta"}, []string{"1"}},
		)
	})
}

type expectedEnumDecl struct {
	baseType string
	keys     []string
	values   []string
}

func TestParserIsolatesSameNameEnumsByDeclarationNode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		src    string
		first  expectedEnumDecl
		second expectedEnumDecl
	}{
		{
			name: "nested sibling classes",
			src: `namespace Consumer;
public class A { public enum State : int { Alpha = 2, Shared = 0 } }
public class B { public enum State : byte { Beta = 255, Other = 1 } }
public enum UniqueKind { Only = 7 }
`,
			first:  expectedEnumDecl{"int", []string{"Alpha", "Shared"}, []string{"2", "0"}},
			second: expectedEnumDecl{"byte", []string{"Beta", "Other"}, []string{"255", "1"}},
		},
		{
			name: "top-level and nested enum",
			src: `namespace Consumer;
public enum State { OuterSecond = 2, OuterFirst = 1 }
public class Wrapper { public enum State : sbyte { InnerNeg = -1, InnerZero = 0 } }
public enum UniqueKind { Only = 7 }
`,
			first:  expectedEnumDecl{"int", []string{"OuterSecond", "OuterFirst"}, []string{"2", "1"}},
			second: expectedEnumDecl{"sbyte", []string{"InnerNeg", "InnerZero"}, []string{"-1", "0"}},
		},
		{
			name: "separate namespace blocks in one file",
			src: `namespace First { public enum State : ushort { One = 1, Two = 2 } }
namespace Second {
	public enum State : int { Three = 3, Four = 4 }
	public enum UniqueKind { Only = 7 }
}
`,
			first:  expectedEnumDecl{"ushort", []string{"One", "Two"}, []string{"1", "2"}},
			second: expectedEnumDecl{"int", []string{"Three", "Four"}, []string{"3", "4"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			info := parseSampleFile(t, "SameNameEnums.cs", tc.src)
			assertIsolatedEnums(t, info, "State", tc.first, tc.second)

			unique := requireEnum(t, info, "UniqueKind")
			if unique.Name != "UniqueKind" || unique.BaseType != "int" {
				t.Fatalf("UniqueKind = %+v, want Name=UniqueKind BaseType=int", unique)
			}
			assertEnumMembers(t, unique, []string{"Only"}, []string{"7"})
		})
	}
}

func parseSampleFile(t *testing.T, name, src string) *ast.FileInfo {
	t.Helper()

	filePath := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(filePath, []byte(src), 0o600); err != nil {
		t.Fatalf("write sample file: %v", err)
	}

	parser, err := query.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}

	info, err := parser.ProcessFile(context.Background(), filePath)
	if err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}
	return info
}

func requireStruct(t *testing.T, info *ast.FileInfo, name string) *ast.StructInfo {
	t.Helper()

	structInfo, ok := info.Structs[name]
	if !ok {
		t.Fatalf("struct %q not found in %v", name, structNames(info))
	}
	return structInfo
}

func structNames(info *ast.FileInfo) []string {
	names := make([]string, 0, len(info.Structs))
	for key, s := range info.Structs {
		names = append(names, key+"("+s.Name+")")
	}
	return names
}

func structsByShortName(info *ast.FileInfo, shortName string) []*ast.StructInfo {
	var matched []*ast.StructInfo
	for _, s := range info.Structs {
		if s.Name == shortName {
			matched = append(matched, s)
		}
	}
	return matched
}

func requireStructWithBase(t *testing.T, structs []*ast.StructInfo, base string) *ast.StructInfo {
	t.Helper()

	for _, s := range structs {
		for _, b := range s.BaseList {
			if b == base {
				return s
			}
		}
	}
	t.Fatalf("no struct with base %q found", base)
	return nil
}

func requireStructWithField(t *testing.T, structs []*ast.StructInfo, fieldName string) *ast.StructInfo {
	t.Helper()

	for _, s := range structs {
		if hasField(s, fieldName) {
			return s
		}
	}
	t.Fatalf("no struct with field %q found", fieldName)
	return nil
}

func requireStructWithoutField(t *testing.T, structs []*ast.StructInfo, fieldName string) *ast.StructInfo {
	t.Helper()

	for _, s := range structs {
		if !hasField(s, fieldName) {
			return s
		}
	}
	t.Fatalf("no struct without field %q found", fieldName)
	return nil
}

func hasField(s *ast.StructInfo, fieldName string) bool {
	for _, field := range s.Fields {
		if field.Name == fieldName {
			return true
		}
	}
	return false
}

func assertFieldNames(t *testing.T, s *ast.StructInfo, want []string) {
	t.Helper()

	got := make([]string, 0, len(s.Fields))
	for _, field := range s.Fields {
		got = append(got, field.Name)
	}
	if len(got) != len(want) {
		t.Fatalf("%s.Fields = %v, want %v", s.Name, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s.Fields = %v, want %v", s.Name, got, want)
		}
	}
}

func assertMethodNames(t *testing.T, s *ast.StructInfo, want []string) {
	t.Helper()

	if len(s.Methods) != len(want) {
		got := make([]string, 0, len(s.Methods))
		for name := range s.Methods {
			got = append(got, name)
		}
		t.Fatalf("%s.Methods = %v, want %v", s.Name, got, want)
	}
	for _, name := range want {
		if _, ok := s.Methods[name]; !ok {
			t.Fatalf("%s missing method %q", s.Name, name)
		}
	}
}

func assertMethodParams(t *testing.T, m *ast.MethodInfo, wantNames, wantTypes []string) {
	t.Helper()

	if m == nil {
		t.Fatal("method is nil")
	}
	if len(m.ParameterNames) != len(wantNames) || len(m.ParameterTypes) != len(wantTypes) {
		t.Fatalf(
			"method %s params = (%v, %v), want (%v, %v)",
			m.Name,
			m.ParameterNames,
			m.ParameterTypes,
			wantNames,
			wantTypes,
		)
	}
	for i := range wantNames {
		if m.ParameterNames[i] != wantNames[i] || m.ParameterTypes[i] != wantTypes[i] {
			t.Fatalf(
				"method %s params[%d] = (%q, %q), want (%q, %q)",
				m.Name,
				i,
				m.ParameterNames[i],
				m.ParameterTypes[i],
				wantNames[i],
				wantTypes[i],
			)
		}
	}
}

func requireEnum(t *testing.T, info *ast.FileInfo, name string) *ast.EnumInfo {
	t.Helper()

	enumInfo, ok := info.Enums[name]
	if !ok {
		t.Fatalf("enum %q not found in %v", name, enumNames(info))
	}
	return enumInfo
}

func enumNames(info *ast.FileInfo) []string {
	names := make([]string, 0, len(info.Enums))
	for key, e := range info.Enums {
		names = append(names, key+"("+e.Name+")")
	}
	return names
}

func enumsByShortName(info *ast.FileInfo, shortName string) []*ast.EnumInfo {
	var matched []*ast.EnumInfo
	for _, e := range info.Enums {
		if e.Name == shortName {
			matched = append(matched, e)
		}
	}
	return matched
}

func requireEnumWithKey(t *testing.T, enums []*ast.EnumInfo, key string) *ast.EnumInfo {
	t.Helper()

	for _, e := range enums {
		for _, k := range e.Keys {
			if k == key {
				return e
			}
		}
	}
	t.Fatalf("no enum with member %q found", key)
	return nil
}

func assertIsolatedEnums(
	t *testing.T,
	info *ast.FileInfo,
	shortName string,
	want ...expectedEnumDecl,
) {
	t.Helper()

	matched := enumsByShortName(info, shortName)
	if len(matched) != len(want) {
		t.Fatalf(
			"%s entries = %d (all=%v), want %d distinct declarations",
			shortName,
			len(matched),
			enumNames(info),
			len(want),
		)
	}
	for _, decl := range want {
		got := requireEnumWithKey(t, matched, decl.keys[0])
		if got.Name != shortName {
			t.Fatalf("enum.Name = %q, want %q", got.Name, shortName)
		}
		if got.BaseType != decl.baseType {
			t.Fatalf("enum.BaseType = %q, want %q", got.BaseType, decl.baseType)
		}
		assertEnumMembers(t, got, decl.keys, decl.values)
	}
}

func assertEnumMembers(t *testing.T, e *ast.EnumInfo, wantKeys, wantValues []string) {
	t.Helper()

	if len(e.Keys) != len(wantKeys) || len(e.Values) != len(wantValues) {
		t.Fatalf(
			"%s members = (%v, %v), want (%v, %v)",
			e.Name,
			e.Keys,
			e.Values,
			wantKeys,
			wantValues,
		)
	}
	for i := range wantKeys {
		if e.Keys[i] != wantKeys[i] || e.Values[i] != wantValues[i] {
			t.Fatalf(
				"%s members[%d] = (%q, %q), want (%q, %q)",
				e.Name,
				i,
				e.Keys[i],
				e.Values[i],
				wantKeys[i],
				wantValues[i],
			)
		}
	}
}
