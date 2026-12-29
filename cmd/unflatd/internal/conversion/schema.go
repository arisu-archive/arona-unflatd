package conversion

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/arisu-archive/arona-unflatd/cmd/unflatd/internal/utils"
	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/ast"
)

var (
	ErrNoTablesOrEnumsFound = errors.New("no tables or enums found")
	ErrNoFieldsFound        = errors.New("no fields found")
)

type SchemaConverter struct {
	logger *slog.Logger
}

func NewSchemaConverter(logger *slog.Logger) *SchemaConverter {
	return &SchemaConverter{logger: logger}
}

func (sc *SchemaConverter) Convert(info *ast.FileInfo) (*fbs.Schema, error) {
	schema := &fbs.Schema{
		Namespace: info.Namespace,
	}

	sc.processStructs(info, schema)
	if err := processEnums(info, schema); err != nil {
		return nil, err
	}
	if len(schema.Tables) == 0 && len(schema.Enums) == 0 {
		return nil, ErrNoTablesOrEnumsFound
	}
	return schema, nil
}

func (sc *SchemaConverter) processStructs(info *ast.FileInfo, schema *fbs.Schema) {
	for _, name := range slices.Sorted(maps.Keys(info.Structs)) {
		structInfo := info.Structs[name]
		if !utils.Contains(structInfo.BaseList, []string{"IFlatbufferObject"}) {
			sc.logger.Debug(
				"struct is not a flatbuffer type",
				"struct",
				structInfo.Name,
				"baseList",
				structInfo.BaseList,
			)
			continue
		}
		if structInfo.HasMethod("Finish" + structInfo.Name + "Buffer") {
			schema.RootTypes = append(schema.RootTypes, structInfo.Name)
		}
		table := sc.createTable(structInfo, info.Namespace)
		if len(table.Fields) == 0 {
			sc.logger.Debug("no fields found in table", "table", structInfo.Name)
			continue
		}
		schema.Tables = append(schema.Tables, table)
	}
}

func (sc *SchemaConverter) createTable(structInfo *ast.StructInfo, fileNamespace string) fbs.Table {
	if len(structInfo.Fields) == 0 {
		return fbs.Table{}
	}

	table := fbs.Table{
		Name: structInfo.Name,
	}

	// Filter the invalid fields first
	validFields := make([]*ast.FieldInfo, 0, len(structInfo.Fields))
	for _, field := range structInfo.Fields {
		// We need to filter out the fields that are not public and are overridden by properties
		sc.logger.Debug("Field", "name", field.Name, "modifiers", field.Modifiers, "type", field.Type)
		if !structInfo.HasMethod("Add"+field.Name) && !structInfo.IsVector(field.Name, field.Type) {
			sc.logger.Debug(
				"Field is not an add method",
				"name", field.Name,
				"modifiers", field.Modifiers,
				"type", field.Type,
			)
			continue
		}
		validFields = append(validFields, field)
	}

	for _, field := range validFields {
		field := sc.createField(structInfo, fileNamespace, field.Name, field.Type)
		if table.FieldExists(field.Name) {
			field.Name = field.Name + "_" + utils.Checksum(field.Name+field.Type)
		}
		table.Fields = append(table.Fields, field)
	}
	return table
}

func (sc *SchemaConverter) createField(
	structInfo *ast.StructInfo,
	fileNamespace, fieldName, fieldType string,
) *fbs.Field {
	if structInfo.IsVector(fieldName, fieldType) {
		vectorFieldName := structInfo.ToVectorFieldName(fieldName)
		vectorFieldType, err := structInfo.GetVectorFieldType(vectorFieldName)
		if err != nil {
			// Since this is called from within a loop, we'll log the error and continue
			sc.logger.Error("failed to get vector field type", "error", err)
			return newConvertedField(vectorFieldName, fieldType, fileNamespace, false)
		}
		return newConvertedField(vectorFieldName, vectorFieldType, fileNamespace, true)
	}
	return newConvertedField(fieldName, fieldType, fileNamespace, false)
}

func newConvertedField(fieldName, rawType, fileNamespace string, isArray bool) *fbs.Field {
	unwrappedType := unwrapNullable(rawType)
	convertedType := mapFieldKeyword(unwrappedType)
	namespace := ExtractNamespace(convertedType)
	if unwrappedType == typeUByte {
		if fileNamespace != "" {
			namespace = fileNamespace
		} else {
			namespace = "global::"
		}
	}
	return &fbs.Field{
		Name:      utils.ToSnakeCase(fieldName),
		Namespace: namespace,
		Type:      convertedType,
		IsArray:   isArray,
	}
}

func processEnums(info *ast.FileInfo, schema *fbs.Schema) error {
	for _, name := range slices.Sorted(maps.Keys(info.Enums)) {
		enumInfo := info.Enums[name]
		members, err := pairEnumMembers(enumInfo.Keys, enumInfo.Values)
		if err != nil {
			return fmt.Errorf("convert enum %q: %w", enumInfo.Name, err)
		}
		values, err := ConvertEnumValues(enumInfo.BaseType, members)
		if err != nil {
			return fmt.Errorf("convert enum %q: %w", enumInfo.Name, err)
		}
		dataType := ConvertFieldType(enumInfo.BaseType)
		schema.Enums = append(schema.Enums, fbs.Enum{
			Name:     enumInfo.Name,
			DataType: dataType,
			Values:   values,
		})
	}
	return nil
}

func pairEnumMembers(keys, values []string) ([]EnumMember, error) {
	if len(keys) != len(values) {
		return nil, fmt.Errorf("enum member count mismatch: %d names, %d values", len(keys), len(values))
	}
	members := make([]EnumMember, len(keys))
	for i := range keys {
		members[i] = EnumMember{
			Name:  keys[i],
			Value: values[i],
		}
	}
	return members, nil
}
