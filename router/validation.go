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

func (validationError ValidationError) Error() string {
	return validationError.Field + ": " + validationError.Message
}

type ValidationErrors []ValidationError

func (validationErrors ValidationErrors) Error() string {
	if len(validationErrors) == 0 {
		return "validation failed"
	}
	errorMessages := make([]string, 0, len(validationErrors))
	for _, validationErrorItem := range validationErrors {
		errorMessages = append(errorMessages, validationErrorItem.Error())
	}
	return strings.Join(errorMessages, "; ")
}

type TagValidator struct{}

func NewTagValidator() *TagValidator { return &TagValidator{} }

func (tagValidator *TagValidator) Validate(targetValue any) error {
	if targetValue == nil {
		return ValidationErrors{{Field: "request", Rule: "required", Message: "is required"}}
	}

	reflectedValue := reflect.ValueOf(targetValue)
	for reflectedValue.Kind() == reflect.Pointer {
		if reflectedValue.IsNil() {
			return ValidationErrors{{Field: "request", Rule: "required", Message: "is required"}}
		}
		reflectedValue = reflectedValue.Elem()
	}

	if reflectedValue.Kind() != reflect.Struct {
		return nil
	}

	var validationErrors ValidationErrors
	validateStructFields(reflectedValue, "", &validationErrors)
	if len(validationErrors) > 0 {
		return validationErrors
	}
	return nil
}

func validateStructFields(targetValue reflect.Value, fieldPrefix string, validationErrors *ValidationErrors) {
	structType := targetValue.Type()

	for fieldIndex := 0; fieldIndex < targetValue.NumField(); fieldIndex++ {
		structField := structType.Field(fieldIndex)
		if structField.PkgPath != "" { // unexported
			continue
		}

		fieldValue := targetValue.Field(fieldIndex)
		fieldName := publicFieldName(structField)
		if fieldPrefix != "" {
			fieldName = fieldPrefix + "." + fieldName
		}

		if structField.Anonymous && indirectKind(fieldValue) == reflect.Struct {
			nestedValue := indirectValue(fieldValue)
			if nestedValue.IsValid() {
				validateStructFields(nestedValue, fieldPrefix, validationErrors)
			}
			continue
		}

		validationRules := strings.Split(structField.Tag.Get("validate"), ",")
		shouldSkipNested := false
		for _, rawValidationRule := range validationRules {
			rawValidationRule = strings.TrimSpace(rawValidationRule)
			if rawValidationRule == "" || rawValidationRule == "-" {
				continue
			}
			if rawValidationRule == "omitempty" && isEmptyValue(fieldValue) {
				shouldSkipNested = true
				break
			}
			ruleName, ruleParameter, _ := strings.Cut(rawValidationRule, "=")
			if ruleErrorMessage := validateRuleCondition(fieldValue, ruleName, ruleParameter); ruleErrorMessage != "" {
				*validationErrors = append(*validationErrors, ValidationError{
					Field:   fieldName,
					Rule:    ruleName,
					Message: ruleErrorMessage,
				})
			}
		}

		if shouldSkipNested {
			continue
		}

		nestedValue := indirectValue(fieldValue)
		if nestedValue.IsValid() {
			if nestedValue.Kind() == reflect.Struct && nestedValue.Type() != reflect.TypeOf(mail.Address{}) {
				validateStructFields(nestedValue, fieldName, validationErrors)
			} else if nestedValue.Kind() == reflect.Slice || nestedValue.Kind() == reflect.Array {
				for sliceIndex := 0; sliceIndex < nestedValue.Len(); sliceIndex++ {
					elementValue := indirectValue(nestedValue.Index(sliceIndex))
					if elementValue.IsValid() && elementValue.Kind() == reflect.Struct &&
						elementValue.Type() != reflect.TypeOf(mail.Address{}) {
						validateStructFields(elementValue, fmt.Sprintf("%s[%d]", fieldName, sliceIndex), validationErrors)
					}
				}
			} else if nestedValue.Kind() == reflect.Map {
				for _, mapKey := range nestedValue.MapKeys() {
					elementValue := indirectValue(nestedValue.MapIndex(mapKey))
					if elementValue.IsValid() && elementValue.Kind() == reflect.Struct &&
						elementValue.Type() != reflect.TypeOf(mail.Address{}) {
						validateStructFields(elementValue, fmt.Sprintf("%s[%v]", fieldName, mapKey.Interface()), validationErrors)
					}
				}
			}
		}
	}
}

func validateRuleCondition(targetValue reflect.Value, ruleName, ruleParameter string) string {
	switch ruleName {
	case "required":
		if isEmptyValue(targetValue) {
			return "is required"
		}
	case "min":
		expectedLimit, parseError := strconv.ParseFloat(ruleParameter, 64)
		if parseError != nil {
			return "has an invalid min rule"
		}
		if !meetsMinimum(targetValue, expectedLimit) {
			return "must be at least " + ruleParameter
		}
	case "max":
		expectedLimit, parseError := strconv.ParseFloat(ruleParameter, 64)
		if parseError != nil {
			return "has an invalid max rule"
		}
		if !meetsMaximum(targetValue, expectedLimit) {
			return "must be at most " + ruleParameter
		}
	case "len":
		expectedLength, parseError := strconv.Atoi(ruleParameter)
		if parseError != nil {
			return "has an invalid len rule"
		}
		if collectionLength(targetValue) != expectedLength {
			return "must have length " + ruleParameter
		}
	case "email":
		stringValue, isString := extractStringValue(targetValue)
		if !isString || stringValue == "" {
			return "must be a valid email address"
		}
		parsedAddress, parseError := mail.ParseAddress(stringValue)
		if parseError != nil || parsedAddress.Address != stringValue || !strings.Contains(stringValue, "@") {
			return "must be a valid email address"
		}
	case "uuid":
		stringValue, isString := extractStringValue(targetValue)
		if !isString || !uuidPattern.MatchString(stringValue) {
			return "must be a valid UUID"
		}
	case "oneof":
		stringValue, isString := extractStringValue(targetValue)
		if !isString {
			return "must be one of: " + ruleParameter
		}
		for _, allowedOption := range strings.Fields(ruleParameter) {
			if stringValue == allowedOption {
				return ""
			}
		}
		return "must be one of: " + ruleParameter
	default:
		return "uses unsupported validation rule " + ruleName
	}
	return ""
}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func publicFieldName(structField reflect.StructField) string {
	for _, tagName := range []string{"json", "form", "query"} {
		tagValue := strings.Split(structField.Tag.Get(tagName), ",")[0]
		if tagValue != "" && tagValue != "-" {
			return tagValue
		}
	}
	return structField.Name
}

func indirectValue(targetValue reflect.Value) reflect.Value {
	for targetValue.IsValid() && (targetValue.Kind() == reflect.Pointer || targetValue.Kind() == reflect.Interface) {
		if targetValue.IsNil() {
			return reflect.Value{}
		}
		targetValue = targetValue.Elem()
	}
	return targetValue
}

func indirectKind(targetValue reflect.Value) reflect.Kind {
	targetValue = indirectValue(targetValue)
	if !targetValue.IsValid() {
		return reflect.Invalid
	}
	return targetValue.Kind()
}

func isEmptyValue(targetValue reflect.Value) bool {
	if !targetValue.IsValid() {
		return true
	}
	switch targetValue.Kind() {
	case reflect.Array:
		return targetValue.IsZero()
	case reflect.Map, reflect.Slice, reflect.String:
		return targetValue.Len() == 0
	case reflect.Bool:
		return !targetValue.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return targetValue.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return targetValue.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return targetValue.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return targetValue.IsNil()
	case reflect.Struct:
		return targetValue.IsZero()
	}
	return false
}

func collectionLength(targetValue reflect.Value) int {
	targetValue = indirectValue(targetValue)
	if !targetValue.IsValid() {
		return 0
	}
	switch targetValue.Kind() {
	case reflect.String:
		return utf8.RuneCountInString(targetValue.String())
	case reflect.Array, reflect.Slice, reflect.Map:
		return targetValue.Len()
	default:
		return -1
	}
}

func extractStringValue(targetValue reflect.Value) (string, bool) {
	targetValue = indirectValue(targetValue)
	if !targetValue.IsValid() || targetValue.Kind() != reflect.String {
		return "", false
	}
	return targetValue.String(), true
}

func extractNumericValue(targetValue reflect.Value) (float64, bool) {
	targetValue = indirectValue(targetValue)
	if !targetValue.IsValid() {
		return 0, false
	}
	switch targetValue.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(targetValue.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(targetValue.Uint()), true
	case reflect.Float32, reflect.Float64:
		return targetValue.Float(), true
	default:
		return 0, false
	}
}

func meetsMinimum(targetValue reflect.Value, expectedLimit float64) bool {
	if numericValue, isNumeric := extractNumericValue(targetValue); isNumeric {
		return numericValue >= expectedLimit
	}
	collectionLengthValue := collectionLength(targetValue)
	return collectionLengthValue >= 0 && float64(collectionLengthValue) >= expectedLimit
}

func meetsMaximum(targetValue reflect.Value, expectedLimit float64) bool {
	if numericValue, isNumeric := extractNumericValue(targetValue); isNumeric {
		return numericValue <= expectedLimit
	}
	collectionLengthValue := collectionLength(targetValue)
	return collectionLengthValue >= 0 && float64(collectionLengthValue) <= expectedLimit
}

func formatValidationMessage(fieldName string, validationError error) error {
	return fmt.Errorf("validate %s: %w", fieldName, validationError)
}
