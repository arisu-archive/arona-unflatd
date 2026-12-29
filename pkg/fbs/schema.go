package fbs

type Schema struct {
	Namespace string
	Imports   []string
	Tables    []Table
	Enums     []Enum
	RootTypes []string
}

type Table struct {
	Name   string
	Fields []*Field
}

func (t Table) FieldExists(name string) bool {
	for _, field := range t.Fields {
		if field.Name == name {
			return true
		}
	}
	return false
}

type Field struct {
	Name      string
	Namespace string
	Type      string
	IsArray   bool
}

type Enum struct {
	Name     string
	DataType string
	Values   []EnumValue
}

type EnumValue struct {
	Name  string
	Value any
}

func (f Field) IsPrimitive() bool {
	// C# allows a user-defined type or alias named "ubyte"; conversion sets
	// Namespace to the declaring lookup scope for those references, whereas
	// mapped C# byte primitives leave Namespace empty.
	primitiveTypes := map[string]bool{
		"bool":    true,
		"byte":    true,
		"ubyte":   f.Namespace == "",
		"sbyte":   true,
		"char":    true,
		"decimal": true,
		"double":  true,
		"float":   true,
		"int":     true,
		"uint":    true,
		"long":    true,
		"ulong":   true,
		"short":   true,
		"ushort":  true,
		"string":  true,
	}
	return primitiveTypes[f.Type]
}
