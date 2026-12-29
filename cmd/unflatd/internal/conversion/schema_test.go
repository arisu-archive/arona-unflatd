package conversion_test

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd/internal/conversion"
	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/ast"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("SchemaConverter", func() {
	var (
		converter *conversion.SchemaConverter
		logger    *slog.Logger
	)

	BeforeEach(func() {
		logger = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelDebug,
		}))
		converter = conversion.NewSchemaConverter(logger)
	})

	Context("when converting a file with an enum", func() {
		It("should convert enum correctly", func() {
			fileInfo := &ast.FileInfo{
				Namespace: "FlatData",
				Enums: map[string]*ast.EnumInfo{
					"TestEnum": {
						Name:     "TestEnum",
						BaseType: "int",
						Keys:     []string{"None", "First", "Second"},
						Values:   []string{"0", "1", "2"},
					},
				},
			}

			schema, err := converter.Convert(fileInfo)
			Expect(err).NotTo(HaveOccurred())
			Expect(schema.Namespace).To(Equal("FlatData"))
			Expect(schema.Enums).To(HaveLen(1))
			Expect(schema.Enums[0].Name).To(Equal("TestEnum"))
			Expect(schema.Enums[0].Values).To(HaveLen(3))
		})

		DescribeTable("should parse enum values by C# base type before mapping FBS type",
			func(baseType string, keys, rawValues []string, wantDataType string, wantValues []fbs.EnumValue) {
				fileInfo := &ast.FileInfo{
					Namespace: "FlatData",
					Enums: map[string]*ast.EnumInfo{
						"SampleEnum": {
							Name:     "SampleEnum",
							BaseType: baseType,
							Keys:     keys,
							Values:   rawValues,
						},
					},
				}

				schema, err := converter.Convert(fileInfo)
				Expect(err).NotTo(HaveOccurred())
				Expect(schema.Enums).To(Equal([]fbs.Enum{
					{
						Name:     "SampleEnum",
						DataType: wantDataType,
						Values:   wantValues,
					},
				}))
			},
			Entry("preserves signed sbyte boundaries and negative values while emitting FBS byte",
				"sbyte",
				[]string{"Max", "Zero", "Invalid", "Min"},
				[]string{"127", "0", "-1", "-128"},
				"byte",
				[]fbs.EnumValue{
					{Name: "Min", Value: int64(-128)},
					{Name: "Invalid", Value: int64(-1)},
					{Name: "Zero", Value: int64(0)},
					{Name: "Max", Value: int64(127)},
				},
			),
			Entry("reads native C# byte as unsigned and emits FBS ubyte",
				"byte",
				[]string{"Max", "Zero", "High", "One"},
				[]string{"255", "0", "128", "1"},
				"ubyte",
				[]fbs.EnumValue{
					{Name: "Zero", Value: uint64(0)},
					{Name: "One", Value: uint64(1)},
					{Name: "High", Value: uint64(128)},
					{Name: "Max", Value: uint64(255)},
				},
			),
			Entry("keeps int enums signed and sorted",
				"int",
				[]string{"Second", "Invalid", "None", "First"},
				[]string{"2", "-1", "0", "1"},
				"int",
				[]fbs.EnumValue{
					{Name: "Invalid", Value: int64(-1)},
					{Name: "None", Value: int64(0)},
					{Name: "First", Value: int64(1)},
					{Name: "Second", Value: int64(2)},
				},
			),
		)

		DescribeTable("should preserve declaration order for tied enum values after sorting numerically",
			func(baseType string, keys, rawValues []string, wantDataType string, wantValues []fbs.EnumValue) {
				const repeatCount = 100
				fileInfo := &ast.FileInfo{
					Namespace: "FlatData",
					Enums: map[string]*ast.EnumInfo{
						"Flag": {
							Name:     "Flag",
							BaseType: baseType,
							Keys:     keys,
							Values:   rawValues,
						},
					},
				}

				for range repeatCount {
					schema, err := converter.Convert(fileInfo)
					Expect(err).NotTo(HaveOccurred())
					Expect(schema.Enums).To(Equal([]fbs.Enum{
						{
							Name:     "Flag",
							DataType: wantDataType,
							Values:   wantValues,
						},
					}))
				}
			},
			Entry("preserves declaration order for tied signed sbyte values",
				"sbyte",
				[]string{"Unknown", "Invalid", "Ok"},
				[]string{"-1", "-1", "0"},
				"byte",
				[]fbs.EnumValue{
					{Name: "Unknown", Value: int64(-1)},
					{Name: "Invalid", Value: int64(-1)},
					{Name: "Ok", Value: int64(0)},
				},
			),
			Entry("preserves signed numeric order and declaration order across unsorted input with ties",
				"sbyte",
				[]string{"Ok", "Unknown", "Invalid", "Min"},
				[]string{"0", "-1", "-1", "-128"},
				"byte",
				[]fbs.EnumValue{
					{Name: "Min", Value: int64(-128)},
					{Name: "Unknown", Value: int64(-1)},
					{Name: "Invalid", Value: int64(-1)},
					{Name: "Ok", Value: int64(0)},
				},
			),
			Entry("preserves declaration order for tied unsigned byte values while emitting ubyte",
				"byte",
				[]string{"Top", "Max", "Zero", "None", "Mid"},
				[]string{"255", "255", "0", "0", "128"},
				"ubyte",
				[]fbs.EnumValue{
					{Name: "Zero", Value: uint64(0)},
					{Name: "None", Value: uint64(0)},
					{Name: "Mid", Value: uint64(128)},
					{Name: "Top", Value: uint64(255)},
					{Name: "Max", Value: uint64(255)},
				},
			),
			Entry("preserves declaration order when three names share a non-minimum value",
				"int",
				[]string{"First", "Wind", "End", "Alias", "None"},
				[]string{"1", "3", "3", "3", "0"},
				"int",
				[]fbs.EnumValue{
					{Name: "None", Value: int64(0)},
					{Name: "First", Value: int64(1)},
					{Name: "Wind", Value: int64(3)},
					{Name: "End", Value: int64(3)},
					{Name: "Alias", Value: int64(3)},
				},
			),
		)

		It("should preserve declaration order across long interleaved tied enum values", func() {
			const rounds = 16
			rawBuckets := []int64{30, -10, 0, 15}
			sortedBuckets := []int64{-10, 0, 15, 30}

			keys := make([]string, 0, rounds*len(rawBuckets))
			rawValues := make([]string, 0, rounds*len(rawBuckets))
			bucketNames := make(map[int64][]string, len(rawBuckets))

			for round := range rounds {
				for _, val := range rawBuckets {
					name := fmt.Sprintf("Member_%02d_v%d", rounds-1-round, val)
					keys = append(keys, name)
					rawValues = append(rawValues, strconv.FormatInt(val, 10))
					bucketNames[val] = append(bucketNames[val], name)
				}
			}

			wantValues := make([]fbs.EnumValue, 0, len(keys))
			for _, val := range sortedBuckets {
				for _, name := range bucketNames[val] {
					wantValues = append(wantValues, fbs.EnumValue{
						Name:  name,
						Value: val,
					})
				}
			}

			fileInfo := &ast.FileInfo{
				Namespace: "FlatData",
				Enums: map[string]*ast.EnumInfo{
					"Interleaved": {
						Name:     "Interleaved",
						BaseType: "int",
						Keys:     keys,
						Values:   rawValues,
					},
				},
			}

			schema, err := converter.Convert(fileInfo)
			Expect(err).NotTo(HaveOccurred())
			Expect(schema.Enums).To(Equal([]fbs.Enum{
				{
					Name:     "Interleaved",
					DataType: "int",
					Values:   wantValues,
				},
			}))
		})

		It("should return enum conversion errors with enum context", func() {
			fileInfo := &ast.FileInfo{
				Enums: map[string]*ast.EnumInfo{
					"Unsupported": {
						Name:     "Unsupported",
						BaseType: "float",
						Keys:     []string{"None"},
						Values:   []string{"0"},
					},
				},
			}

			schema, err := converter.Convert(fileInfo)

			Expect(err).To(MatchError(ContainSubstring(`convert enum "Unsupported"`)))
			Expect(schema).To(BeNil())
		})

		It("should return an error when enum member names and values counts differ", func() {
			fileInfo := &ast.FileInfo{
				Enums: map[string]*ast.EnumInfo{
					"Mismatched": {
						Name:     "Mismatched",
						BaseType: "int",
						Keys:     []string{"None", "First"},
						Values:   []string{"0"},
					},
				},
			}

			schema, err := converter.Convert(fileInfo)

			Expect(err).To(MatchError(ContainSubstring(`convert enum "Mismatched"`)))
			Expect(schema).To(BeNil())
		})

		It("should preserve EnumInfo.Name when distinct map keys share a short name", func() {
			fileInfo := &ast.FileInfo{
				Namespace: "FlatData",
				Enums: map[string]*ast.EnumInfo{
					"ns:FlatData/class_declaration:A/enum_declaration:State": {
						Name:     "State",
						BaseType: "byte",
						Keys:     []string{"Idle"},
						Values:   []string{"0"},
					},
					"ns:FlatData/class_declaration:B/enum_declaration:State": {
						Name:     "State",
						BaseType: "sbyte",
						Keys:     []string{"Invalid"},
						Values:   []string{"-1"},
					},
				},
			}

			schema, err := converter.Convert(fileInfo)
			Expect(err).NotTo(HaveOccurred())
			Expect(schema.Enums).To(Equal([]fbs.Enum{
				{
					Name:     "State",
					DataType: "ubyte",
					Values:   []fbs.EnumValue{{Name: "Idle", Value: uint64(0)}},
				},
				{
					Name:     "State",
					DataType: "byte",
					Values:   []fbs.EnumValue{{Name: "Invalid", Value: int64(-1)}},
				},
			}))
		})
	})

	Context("when declarations come from maps", func() {
		It("should order tables and enums by name", func() {
			fileInfo := &ast.FileInfo{
				Structs: map[string]*ast.StructInfo{
					"Zulu":  flatbufferStruct("Zulu"),
					"Alpha": flatbufferStruct("Alpha"),
					"Mike":  flatbufferStruct("Mike"),
					"Bravo": flatbufferStruct("Bravo"),
				},
				Enums: map[string]*ast.EnumInfo{
					"ZuluEnum":  enumInfo("ZuluEnum"),
					"AlphaEnum": enumInfo("AlphaEnum"),
					"MikeEnum":  enumInfo("MikeEnum"),
					"BravoEnum": enumInfo("BravoEnum"),
				},
			}

			schema, err := converter.Convert(fileInfo)
			Expect(err).NotTo(HaveOccurred())

			tableNames := make([]string, 0, len(schema.Tables))
			for _, table := range schema.Tables {
				tableNames = append(tableNames, table.Name)
			}
			Expect(tableNames).To(Equal([]string{"Alpha", "Bravo", "Mike", "Zulu"}))

			enumNames := make([]string, 0, len(schema.Enums))
			for _, enum := range schema.Enums {
				enumNames = append(enumNames, enum.Name)
			}
			Expect(enumNames).To(Equal([]string{"AlphaEnum", "BravoEnum", "MikeEnum", "ZuluEnum"}))
		})
	})

	Context("when converting a file with a struct", func() {
		Context("when the struct is a flatbuffer type", func() {
			It("should convert struct to table correctly", func() {
				fileInfo := &ast.FileInfo{
					Namespace: "FlatData",
					Structs: map[string]*ast.StructInfo{
						"TestTable": {
							Name:     "TestTable",
							BaseList: []string{"IFlatbufferObject"},
							Fields: []*ast.FieldInfo{
								{
									Name:      "Id",
									Type:      "int",
									Modifiers: []string{"public"},
								},
								{
									Name:      "Name",
									Type:      "string",
									Modifiers: []string{"public"},
								},
							},
							Methods: map[string]*ast.MethodInfo{
								"AddId": {
									Name:           "AddId",
									Modifiers:      []string{"public", "static"},
									ReturnType:     "void",
									ParameterNames: []string{"builder", "id"},
									ParameterTypes: []string{"FlatBufferBuilder", "int"},
								},
								"AddName": {
									Name:           "AddName",
									Modifiers:      []string{"public", "static"},
									ReturnType:     "void",
									ParameterNames: []string{"builder", "nameOffset"},
									ParameterTypes: []string{"FlatBufferBuilder", "StringOffset"},
								},
							},
						},
					},
				}

				schema, err := converter.Convert(fileInfo)
				Expect(err).NotTo(HaveOccurred())
				Expect(schema.Tables).To(HaveLen(1))
				Expect(schema.Tables[0].Name).To(Equal("TestTable"))
				Expect(schema.Tables[0].Fields).To(HaveLen(2))
			})

			It("should extract namespace after unwrapping nullable qualified types", func() {
				fileInfo := &ast.FileInfo{
					Namespace: "Consumer",
					Structs: map[string]*ast.StructInfo{
						"Holder": {
							Name:     "Holder",
							BaseList: []string{"IFlatbufferObject"},
							Fields: []*ast.FieldInfo{
								{
									Name:      "Wrapped",
									Type:      "Nullable<Domain.Category>",
									Modifiers: []string{"public"},
								},
								{
									Name:      "Optional",
									Type:      "Domain.Category?",
									Modifiers: []string{"public"},
								},
							},
							Methods: map[string]*ast.MethodInfo{
								"AddWrapped":  {Name: "AddWrapped"},
								"AddOptional": {Name: "AddOptional"},
							},
						},
					},
				}

				schema, err := converter.Convert(fileInfo)
				Expect(err).NotTo(HaveOccurred())
				Expect(schema.Tables).To(HaveLen(1))
				Expect(schema.Tables[0].Fields).To(HaveLen(2))
				Expect(schema.Tables[0].Fields[0].Namespace).To(Equal("Domain"))
				Expect(schema.Tables[0].Fields[0].Type).To(Equal("Domain.Category"))
				Expect(schema.Tables[0].Fields[1].Namespace).To(Equal("Domain"))
				Expect(schema.Tables[0].Fields[1].Type).To(Equal("Domain.Category"))
			})

			It("should map byte and sbyte across scalar, nullable, and vector fields", func() {
				fileInfo := &ast.FileInfo{
					Namespace: "FlatData",
					Structs: map[string]*ast.StructInfo{
						"ByteTable": {
							Name:     "ByteTable",
							BaseList: []string{"IFlatbufferObject"},
							Fields: []*ast.FieldInfo{
								{Name: "UnsignedScalar", Type: "byte", Modifiers: []string{"public"}},
								{Name: "SignedScalar", Type: "sbyte", Modifiers: []string{"public"}},
								{Name: "NullableUnsigned", Type: "byte?", Modifiers: []string{"public"}},
								{Name: "WrappedUnsigned", Type: "Nullable<byte>", Modifiers: []string{"public"}},
								{Name: "NullableSigned", Type: "sbyte?", Modifiers: []string{"public"}},
								{Name: "WrappedSigned", Type: "Nullable<sbyte>", Modifiers: []string{"public"}},
								{Name: "UnsignedVecLength", Type: "int", Modifiers: []string{"public"}},
								{Name: "SignedVecLength", Type: "int", Modifiers: []string{"public"}},
								{Name: "NullableUnsignedVecLength", Type: "int", Modifiers: []string{"public"}},
								{Name: "WrappedSignedVecLength", Type: "int", Modifiers: []string{"public"}},
							},
							Methods: map[string]*ast.MethodInfo{
								"AddUnsignedScalar":               {Name: "AddUnsignedScalar"},
								"AddSignedScalar":                 {Name: "AddSignedScalar"},
								"AddNullableUnsigned":             {Name: "AddNullableUnsigned"},
								"AddWrappedUnsigned":              {Name: "AddWrappedUnsigned"},
								"AddNullableSigned":               {Name: "AddNullableSigned"},
								"AddWrappedSigned":                {Name: "AddWrappedSigned"},
								"StartUnsignedVecVector":          {Name: "StartUnsignedVecVector"},
								"CreateUnsignedVecVector":         {Name: "CreateUnsignedVecVector"},
								"UnsignedVec":                     {Name: "UnsignedVec", ReturnType: "byte"},
								"StartSignedVecVector":            {Name: "StartSignedVecVector"},
								"CreateSignedVecVector":           {Name: "CreateSignedVecVector"},
								"SignedVec":                       {Name: "SignedVec", ReturnType: "sbyte"},
								"StartNullableUnsignedVecVector":  {Name: "StartNullableUnsignedVecVector"},
								"CreateNullableUnsignedVecVector": {Name: "CreateNullableUnsignedVecVector"},
								"NullableUnsignedVec": {
									Name:       "NullableUnsignedVec",
									ReturnType: "byte?",
								},
								"StartWrappedSignedVecVector":  {Name: "StartWrappedSignedVecVector"},
								"CreateWrappedSignedVecVector": {Name: "CreateWrappedSignedVecVector"},
								"WrappedSignedVec": {
									Name:       "WrappedSignedVec",
									ReturnType: "Nullable<sbyte>",
								},
							},
						},
					},
				}

				schema, err := converter.Convert(fileInfo)
				Expect(err).NotTo(HaveOccurred())
				Expect(schema.Tables).To(HaveLen(1))
				Expect(schema.Tables[0].Fields).To(Equal([]*fbs.Field{
					{Name: "unsigned_scalar", Type: "ubyte"},
					{Name: "signed_scalar", Type: "byte"},
					{Name: "nullable_unsigned", Type: "ubyte"},
					{Name: "wrapped_unsigned", Type: "ubyte"},
					{Name: "nullable_signed", Type: "byte"},
					{Name: "wrapped_signed", Type: "byte"},
					{Name: "unsigned_vec", Type: "ubyte", IsArray: true},
					{Name: "signed_vec", Type: "byte", IsArray: true},
					{Name: "nullable_unsigned_vec", Type: "ubyte", IsArray: true},
					{Name: "wrapped_signed_vec", Type: "byte", IsArray: true},
				}))
				for _, field := range schema.Tables[0].Fields {
					Expect(field.IsPrimitive()).To(BeTrue(), "expected %s (%s) to be primitive", field.Name, field.Type)
				}
			})

			It("should preserve source ubyte references as non-primitive alongside genuine byte and sbyte", func() {
				fileInfo := &ast.FileInfo{
					Namespace: "FlatData",
					Structs: map[string]*ast.StructInfo{
						"MixedPacket": {
							Name:     "MixedPacket",
							BaseList: []string{"IFlatbufferObject"},
							Fields: []*ast.FieldInfo{
								{Name: "RawByte", Type: "byte", Modifiers: []string{"public"}},
								{Name: "RawSigned", Type: "sbyte", Modifiers: []string{"public"}},
								{Name: "AliasDirect", Type: "ubyte", Modifiers: []string{"public"}},
								{Name: "AliasOpt", Type: "ubyte?", Modifiers: []string{"public"}},
								{Name: "AliasWrapped", Type: "Nullable<ubyte>", Modifiers: []string{"public"}},
								{Name: "QualifiedUByte", Type: "Domain.ubyte", Modifiers: []string{"public"}},
								{Name: "AliasVecLength", Type: "int", Modifiers: []string{"public"}},
								{Name: "AliasOptVecLength", Type: "int", Modifiers: []string{"public"}},
								{Name: "AliasWrapVecLength", Type: "int", Modifiers: []string{"public"}},
								{Name: "ByteVecLength", Type: "int", Modifiers: []string{"public"}},
							},
							Methods: map[string]*ast.MethodInfo{
								"AddRawByte":               {Name: "AddRawByte"},
								"AddRawSigned":             {Name: "AddRawSigned"},
								"AddAliasDirect":           {Name: "AddAliasDirect"},
								"AddAliasOpt":              {Name: "AddAliasOpt"},
								"AddAliasWrapped":          {Name: "AddAliasWrapped"},
								"AddQualifiedUByte":        {Name: "AddQualifiedUByte"},
								"StartAliasVecVector":      {Name: "StartAliasVecVector"},
								"CreateAliasVecVector":     {Name: "CreateAliasVecVector"},
								"AliasVec":                 {Name: "AliasVec", ReturnType: "ubyte"},
								"StartAliasOptVecVector":   {Name: "StartAliasOptVecVector"},
								"CreateAliasOptVecVector":  {Name: "CreateAliasOptVecVector"},
								"AliasOptVec":              {Name: "AliasOptVec", ReturnType: "ubyte?"},
								"StartAliasWrapVecVector":  {Name: "StartAliasWrapVecVector"},
								"CreateAliasWrapVecVector": {Name: "CreateAliasWrapVecVector"},
								"AliasWrapVec": {
									Name:       "AliasWrapVec",
									ReturnType: "Nullable<ubyte>",
								},
								"StartByteVecVector":  {Name: "StartByteVecVector"},
								"CreateByteVecVector": {Name: "CreateByteVecVector"},
								"ByteVec":             {Name: "ByteVec", ReturnType: "byte"},
							},
						},
					},
				}

				schema, err := converter.Convert(fileInfo)
				Expect(err).NotTo(HaveOccurred())
				Expect(schema.Tables).To(HaveLen(1))
				Expect(schema.Tables[0].Fields).To(Equal([]*fbs.Field{
					{Name: "raw_byte", Type: "ubyte"},
					{Name: "raw_signed", Type: "byte"},
					{Name: "alias_direct", Namespace: "FlatData", Type: "ubyte"},
					{Name: "alias_opt", Namespace: "FlatData", Type: "ubyte"},
					{Name: "alias_wrapped", Namespace: "FlatData", Type: "ubyte"},
					{Name: "qualified_u_byte", Namespace: "Domain", Type: "Domain.ubyte"},
					{Name: "alias_vec", Namespace: "FlatData", Type: "ubyte", IsArray: true},
					{Name: "alias_opt_vec", Namespace: "FlatData", Type: "ubyte", IsArray: true},
					{Name: "alias_wrap_vec", Namespace: "FlatData", Type: "ubyte", IsArray: true},
					{Name: "byte_vec", Type: "ubyte", IsArray: true},
				}))

				wantPrimitive := []bool{true, true, false, false, false, false, false, false, false, true}
				for i, field := range schema.Tables[0].Fields {
					Expect(field.IsPrimitive()).To(
						Equal(wantPrimitive[i]),
						"unexpected IsPrimitive for %s (%s)",
						field.Name,
						field.Type,
					)
				}
			})

			It("should scope global-namespace ubyte references to global:: while keeping byte primitive", func() {
				fileInfo := &ast.FileInfo{
					Namespace: "",
					Structs: map[string]*ast.StructInfo{
						"GlobalPacket": {
							Name:     "GlobalPacket",
							BaseList: []string{"IFlatbufferObject"},
							Fields: []*ast.FieldInfo{
								{Name: "RawByte", Type: "byte", Modifiers: []string{"public"}},
								{Name: "GlobalRef", Type: "ubyte", Modifiers: []string{"public"}},
								{Name: "GlobalWrapped", Type: "Nullable<ubyte>", Modifiers: []string{"public"}},
								{Name: "GlobalVecLength", Type: "int", Modifiers: []string{"public"}},
							},
							Methods: map[string]*ast.MethodInfo{
								"AddRawByte":            {Name: "AddRawByte"},
								"AddGlobalRef":          {Name: "AddGlobalRef"},
								"AddGlobalWrapped":      {Name: "AddGlobalWrapped"},
								"StartGlobalVecVector":  {Name: "StartGlobalVecVector"},
								"CreateGlobalVecVector": {Name: "CreateGlobalVecVector"},
								"GlobalVec":             {Name: "GlobalVec", ReturnType: "ubyte?"},
							},
						},
					},
				}

				schema, err := converter.Convert(fileInfo)
				Expect(err).NotTo(HaveOccurred())
				Expect(schema.Tables).To(HaveLen(1))
				Expect(schema.Tables[0].Fields).To(Equal([]*fbs.Field{
					{Name: "raw_byte", Type: "ubyte"},
					{Name: "global_ref", Namespace: "global::", Type: "ubyte"},
					{Name: "global_wrapped", Namespace: "global::", Type: "ubyte"},
					{Name: "global_vec", Namespace: "global::", Type: "ubyte", IsArray: true},
				}))

				wantPrimitive := []bool{true, false, false, false}
				for i, field := range schema.Tables[0].Fields {
					Expect(field.IsPrimitive()).To(Equal(wantPrimitive[i]))
				}
			})

			Context("when the struct is not a flatbuffer type", func() {
				It("should not convert the struct", func() {
					fileInfo := &ast.FileInfo{
						Namespace: "FlatData",
						Structs: map[string]*ast.StructInfo{
							"TestTable": {
								Name:     "TestTable",
								BaseList: []string{"NotFlatBufferType"},
							},
						},
					}

					schema, err := converter.Convert(fileInfo)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("no tables or enums found"))
					Expect(schema).To(BeNil())
				})
			})
		})
	})
})

func flatbufferStruct(name string) *ast.StructInfo {
	return &ast.StructInfo{
		Name:     name,
		BaseList: []string{"IFlatbufferObject"},
		Fields: []*ast.FieldInfo{
			{Name: "ID", Type: "int", Modifiers: []string{"public"}},
		},
		Methods: map[string]*ast.MethodInfo{
			"AddID": {Name: "AddID"},
		},
	}
}

func enumInfo(name string) *ast.EnumInfo {
	return &ast.EnumInfo{
		Name:     name,
		BaseType: "int",
		Keys:     []string{"None"},
		Values:   []string{"0"},
	}
}
