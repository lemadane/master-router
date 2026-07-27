package router

import (
	"fmt"
	"net/mail"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type ValidationError struct {
	Field   string
	Rule    string
	Message string
}

func (e ValidationError) Error() string {
	return e.Field + ": " + e.Message
}

type ValidationErrors []ValidationError

func (e ValidationErrors) Error() string {
	if len(e) == 0 {
		return "validation failed"
	}
	messages := make([]string, 0, len(e))
	for _, item := range e {
		messages = append(messages, item.Error())
	}
	return strings.Join(messages, "; ")
}

type TagValidator struct{}

func NewTagValidator() *TagValidator { return &TagValidator{} }

func (v *TagValidator) Validate(value any) error {
	if value == nil {
		return ValidationErrors{{Field: "request", Rule: "required", Message: "is required"}}
	}

	reflected := reflect.ValueOf(value)
	for reflected.Kind() == reflect.Pointer {
		if reflected.IsNil() {
			return ValidationErrors{{Field: "request", Rule: "required", Message: "is required"}}
		}
		reflected = reflected.Elem()
	}

	if reflected.Kind() != reflect.Struct {
		return nil
	}

	var result ValidationErrors
	validateStruct(reflected, "", &result)
	if len(result) > 0 {
		return result
	}
	return nil
}

func validateStruct(value reflect.Value, prefix string, result *ValidationErrors) {
	typ := value.Type()

	for i := 0; i < value.NumField(); i++ {
		fieldType := typ.Field(i)
		if fieldType.PkgPath != "" { // unexported
			continue
		}

		fieldValue := value.Field(i)
		fieldName := publicFieldName(fieldType)
		if prefix != "" {
			fieldName = prefix + "." + fieldName
		}

		if fieldType.Anonymous && indirectKind(fieldValue) == reflect.Struct {
			nested := indirectValue(fieldValue)
			if nested.IsValid() {
				validateStruct(nested, prefix, result)
			}
			continue
		}

		rules := strings.Split(fieldType.Tag.Get("validate"), ",")
		skipNested := false
		for _, rawRule := range rules {
			rawRule = strings.TrimSpace(rawRule)
			if rawRule == "" || rawRule == "-" {
				continue
			}
			if rawRule == "omitempty" && isEmptyValue(fieldValue) {
				skipNested = true
				break
			}
			name, parameter, _ := strings.Cut(rawRule, "=")
			if message := validateRule(fieldValue, name, parameter); message != "" {
				*result = append(*result, ValidationError{
					Field:   fieldName,
					Rule:    name,
					Message: message,
				})
			}
		}

		if skipNested {
			continue
		}

		nested := indirectValue(fieldValue)
		if nested.IsValid() {
			if nested.Kind() == reflect.Struct && nested.Type() != reflect.TypeOf(mail.Address{}) {
				validateStruct(nested, fieldName, result)
			} else if nested.Kind() == reflect.Slice || nested.Kind() == reflect.Array {
				for idx := 0; idx < nested.Len(); idx++ {
					elem := indirectValue(nested.Index(idx))
					if elem.IsValid() && elem.Kind() == reflect.Struct &&
						elem.Type() != reflect.TypeOf(mail.Address{}) {
						validateStruct(elem, fmt.Sprintf("%s[%d]", fieldName, idx), result)
					}
				}
			} else if nested.Kind() == reflect.Map {
				for _, key := range nested.MapKeys() {
					elem := indirectValue(nested.MapIndex(key))
					if elem.IsValid() && elem.Kind() == reflect.Struct &&
						elem.Type() != reflect.TypeOf(mail.Address{}) {
						validateStruct(elem, fmt.Sprintf("%s[%v]", fieldName, key.Interface()), result)
					}
				}
			}
		}
	}
}

func validateRule(value reflect.Value, rule, parameter string) string {
	switch rule {
	case "required":
		if isEmptyValue(value) {
			return "is required"
		}
	case "min":
		expected, err := strconv.ParseFloat(parameter, 64)
		if err != nil {
			return "has an invalid min rule"
		}
		if !meetsMin(value, expected) {
			return "must be at least " + parameter
		}
	case "max":
		expected, err := strconv.ParseFloat(parameter, 64)
		if err != nil {
			return "has an invalid max rule"
		}
		if !meetsMax(value, expected) {
			return "must be at most " + parameter
		}
	case "len":
		expected, err := strconv.Atoi(parameter)
		if err != nil {
			return "has an invalid len rule"
		}
		if collectionLength(value) != expected {
			return "must have length " + parameter
		}
	case "email":
		text, ok := stringValue(value)
		if !ok || text == "" {
			return "must be a valid email address"
		}
		address, err := mail.ParseAddress(text)
		if err != nil || address.Address != text || !strings.Contains(text, "@") {
			return "must be a valid email address"
		}
	case "uuid":
		text, ok := stringValue(value)
		if !ok || !uuidPattern.MatchString(text) {
			return "must be a valid UUID"
		}
	case "oneof":
		text, ok := stringValue(value)
		if !ok {
			return "must be one of: " + parameter
		}
		for _, allowed := range strings.Fields(parameter) {
			if text == allowed {
				return ""
			}
		}
		return "must be one of: " + parameter
	default:
		return "uses unsupported validation rule " + rule
	}
	return ""
}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func publicFieldName(field reflect.StructField) string {
	for _, tagName := range []string{"json", "form", "query"} {
		tag := strings.Split(field.Tag.Get(tagName), ",")[0]
		if tag != "" && tag != "-" {
			return tag
		}
	}
	return field.Name
}

func indirectValue(value reflect.Value) reflect.Value {
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if value.IsNil() {
			return reflect.Value{}
		}
		value = value.Elem()
	}
	return value
}

func indirectKind(value reflect.Value) reflect.Kind {
	value = indirectValue(value)
	if !value.IsValid() {
		return reflect.Invalid
	}
	return value.Kind()
}

func isEmptyValue(value reflect.Value) bool {
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Array:
		return value.IsZero()
	case reflect.Map, reflect.Slice, reflect.String:
		return value.Len() == 0
	case reflect.Bool:
		return !value.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return value.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return value.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return value.IsNil()
	case reflect.Struct:
		return value.IsZero()
	}
	return false
}

func collectionLength(value reflect.Value) int {
	value = indirectValue(value)
	if !value.IsValid() {
		return 0
	}
	switch value.Kind() {
	case reflect.String:
		return utf8.RuneCountInString(value.String())
	case reflect.Array, reflect.Slice, reflect.Map:
		return value.Len()
	default:
		return -1
	}
}

func stringValue(value reflect.Value) (string, bool) {
	value = indirectValue(value)
	if !value.IsValid() || value.Kind() != reflect.String {
		return "", false
	}
	return value.String(), true
}

func numericValue(value reflect.Value) (float64, bool) {
	value = indirectValue(value)
	if !value.IsValid() {
		return 0, false
	}
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(value.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(value.Uint()), true
	case reflect.Float32, reflect.Float64:
		return value.Float(), true
	default:
		return 0, false
	}
}

func meetsMin(value reflect.Value, expected float64) bool {
	if number, ok := numericValue(value); ok {
		return number >= expected
	}
	length := collectionLength(value)
	return length >= 0 && float64(length) >= expected
}

func meetsMax(value reflect.Value, expected float64) bool {
	if number, ok := numericValue(value); ok {
		return number <= expected
	}
	length := collectionLength(value)
	return length >= 0 && float64(length) <= expected
}

func validationMessage(field string, err error) error {
	return fmt.Errorf("validate %s: %w", field, err)
}
