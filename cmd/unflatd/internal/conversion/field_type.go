package conversion

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
)

type EnumMember struct {
	Name  string
	Value string
}

const (
	typeByte  = "byte"
	typeSByte = "sbyte"
	typeUByte = "ubyte"
)

func ExtractNamespace(fieldType string) string {
	if idx := strings.LastIndex(fieldType, "."); idx != -1 {
		return fieldType[:idx]
	}
	return ""
}

func ConvertFieldType(fieldType string) string {
	return mapFieldKeyword(unwrapNullable(fieldType))
}

func unwrapNullable(fieldType string) string {
	// Unwrap one layer of Nullable<T> or T? before mapping scalar keywords.
	if strings.HasPrefix(fieldType, "Nullable<") && strings.HasSuffix(fieldType, ">") {
		return strings.TrimSuffix(strings.TrimPrefix(fieldType, "Nullable<"), ">")
	}
	if strings.HasSuffix(fieldType, "?") {
		return strings.TrimSuffix(fieldType, "?")
	}
	return fieldType
}

func mapFieldKeyword(fieldType string) string {
	switch fieldType {
	case typeByte:
		return typeUByte
	case typeSByte:
		return typeByte
	default:
		return fieldType
	}
}

func ConvertEnumValues(dataType string, members []EnumMember) ([]fbs.EnumValue, error) {
	// sbyte,byte,short,ushort,int,uint,long,ulong.
	converted := make([]fbs.EnumValue, 0, len(members))
	switch dataType {
	case "int", "short", typeSByte, "long":
		for _, member := range members {
			if val, err := strconv.ParseInt(member.Value, 10, 64); err == nil {
				converted = append(converted, fbs.EnumValue{
					Name:  member.Name,
					Value: val,
				})
			}
		}
	case "uint", "ushort", typeByte, "ulong":
		for _, member := range members {
			if val, err := strconv.ParseUint(member.Value, 10, 64); err == nil {
				converted = append(converted, fbs.EnumValue{
					Name:  member.Name,
					Value: val,
				})
			}
		}
	default:
		return nil, fmt.Errorf("unsupported enum type %q", dataType)
	}
	slices.SortStableFunc(converted, compareEnumValues)
	return converted, nil
}

func compareEnumValues(left, right fbs.EnumValue) int {
	switch leftValue := left.Value.(type) {
	case int64:
		if rightValue, ok := right.Value.(int64); ok {
			return cmp.Compare(leftValue, rightValue)
		}
	case uint64:
		if rightValue, ok := right.Value.(uint64); ok {
			return cmp.Compare(leftValue, rightValue)
		}
	default:
		return 0
	}
	return 0
}
