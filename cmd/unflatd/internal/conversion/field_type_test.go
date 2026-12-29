package conversion_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd/internal/conversion"
	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
)

var _ = Describe("FieldType", func() {
	Context("ExtractNamespaceType", func() {
		It("should extract namespace and name correctly", func() {
			result := conversion.ExtractNamespace("MyNamespace.MyType")
			Expect(result).To(Equal("MyNamespace"))
		})

		It("should handle types without namespace", func() {
			result := conversion.ExtractNamespace("MyType")
			Expect(result).To(Equal(""))
		})

		It("should handle empty string", func() {
			result := conversion.ExtractNamespace("")
			Expect(result).To(Equal(""))
		})

		It("should handle multiple dots in type", func() {
			result := conversion.ExtractNamespace("A.B.C.MyType")
			Expect(result).To(Equal("A.B.C"))
		})
	})

	Context("ConvertFieldType", func() {
		DescribeTable("should unwrap one nullable layer and map byte/sbyte keywords once",
			func(input, want string) {
				Expect(conversion.ConvertFieldType(input)).To(Equal(want))
			},
			Entry("unwraps Nullable<int>", "Nullable<int>", "int"),
			Entry("unwraps int?", "int?", "int"),
			Entry("passes through regular types", "string", "string"),
			Entry("converts sbyte to byte", "sbyte", "byte"),
			Entry("converts byte to ubyte", "byte", "ubyte"),
			Entry("converts sbyte? to byte", "sbyte?", "byte"),
			Entry("converts Nullable<sbyte> to byte", "Nullable<sbyte>", "byte"),
			Entry("converts byte? to ubyte", "byte?", "ubyte"),
			Entry("converts Nullable<byte> to ubyte", "Nullable<byte>", "ubyte"),
			Entry("does not remap ubyte", "ubyte", "ubyte"),
			Entry("unwraps ubyte?", "ubyte?", "ubyte"),
			Entry("unwraps Nullable<ubyte>", "Nullable<ubyte>", "ubyte"),
			Entry("preserves qualified names ending in byte", "Domain.byte", "Domain.byte"),
			Entry("preserves qualified names ending in sbyte", "Domain.sbyte", "Domain.sbyte"),
			Entry("preserves qualified names ending in ubyte", "Domain.ubyte", "Domain.ubyte"),
			Entry("unwraps nullable qualified types", "Nullable<Domain.Category>", "Domain.Category"),
			Entry("unwraps suffix nullable qualified types", "Domain.Category?", "Domain.Category"),
			Entry("unwraps only one nullable layer", "Nullable<sbyte?>", "sbyte?"),
		)
	})

	Context("ConvertEnumValues", func() {
		It("should convert int enum values", func() {
			members := []conversion.EnumMember{
				{Name: "None", Value: "0"},
				{Name: "First", Value: "1"},
				{Name: "Second", Value: "2"},
			}
			result, err := conversion.ConvertEnumValues("int", members)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal([]fbs.EnumValue{
				{Name: "None", Value: int64(0)},
				{Name: "First", Value: int64(1)},
				{Name: "Second", Value: int64(2)},
			}))
		})

		It("should convert uint enum values", func() {
			members := []conversion.EnumMember{
				{Name: "None", Value: "0"},
				{Name: "First", Value: "1"},
				{Name: "Second", Value: "2"},
			}
			result, err := conversion.ConvertEnumValues("uint", members)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal([]fbs.EnumValue{
				{Name: "None", Value: uint64(0)},
				{Name: "First", Value: uint64(1)},
				{Name: "Second", Value: uint64(2)},
			}))
		})

		It("should stably preserve declaration order for tied values", func() {
			members := []conversion.EnumMember{
				{Name: "Wind", Value: "3"},
				{Name: "End", Value: "3"},
				{Name: "Alpha", Value: "3"},
				{Name: "Zero", Value: "0"},
			}
			result, err := conversion.ConvertEnumValues("int", members)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal([]fbs.EnumValue{
				{Name: "Zero", Value: int64(0)},
				{Name: "Wind", Value: int64(3)},
				{Name: "End", Value: int64(3)},
				{Name: "Alpha", Value: int64(3)},
			}))
		})

		It("should return an error for an unsupported enum type", func() {
			result, err := conversion.ConvertEnumValues("float", []conversion.EnumMember{
				{Name: "None", Value: "0"},
			})

			Expect(err).To(MatchError(ContainSubstring(`unsupported enum type "float"`)))
			Expect(result).To(BeNil())
		})
	})
})
