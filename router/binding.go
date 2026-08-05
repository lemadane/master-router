package router

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Bind decodes the request body according to Content-Type and validates it.
// Supported formats are application/json, application/x-www-form-urlencoded,
// and multipart/form-data.
func (context *Context) Bind(destination any) error {
	if destination == nil {
		return NewHTTPError(http.StatusBadRequest, "Binding destination is required", nil)
	}

	contentType := context.Request.Header.Get("Content-Type")
	mediaType := ""
	if contentType != "" {
		parsedMediaType, _, parseError := mime.ParseMediaType(contentType)
		if parseError != nil {
			return NewHTTPError(http.StatusBadRequest, "Invalid Content-Type header", parseError)
		}
		mediaType = parsedMediaType
	}

	switch mediaType {
	case "application/json", "application/problem+json":
		if bindError := context.bindJSONContent(destination); bindError != nil {
			return bindError
		}
	case "application/x-www-form-urlencoded", "":
		if bindError := context.bindFormData(destination); bindError != nil {
			return bindError
		}
	case "multipart/form-data":
		if bindError := context.bindMultipartFormData(destination); bindError != nil {
			return bindError
		}
	default:
		return NewHTTPError(
			http.StatusUnsupportedMediaType,
			"Unsupported request Content-Type",
			nil,
		)
	}

	return context.Validate(destination)
}

// BindQuery decodes URL query parameters and validates the destination.
func (context *Context) BindQuery(destination any) error {
	if bindError := bindURLValues(destination, context.Request.URL.Query(), "query"); bindError != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid query parameters", bindError)
	}
	return context.Validate(destination)
}

// BindPathParameters decodes path parameters and validates the destination.
func (context *Context) BindPathParameters(destination any) error {
	targetValue := reflect.ValueOf(destination)
	if targetValue.Kind() != reflect.Pointer || targetValue.IsNil() {
		return errors.New("destination must be a non-nil pointer")
	}

	targetValue = targetValue.Elem()
	if targetValue.Kind() != reflect.Struct {
		return errors.New("destination must point to a struct")
	}

	if bindError := context.bindPathParameters(targetValue); bindError != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid path parameters", bindError)
	}
	return context.Validate(destination)
}

func (context *Context) bindPathParameters(targetValue reflect.Value) error {
	structType := targetValue.Type()
	for fieldIndex := 0; fieldIndex < targetValue.NumField(); fieldIndex++ {
		structField := targetValue.Field(fieldIndex)
		fieldType := structType.Field(fieldIndex)
		if fieldType.PkgPath != "" || !structField.CanSet() {
			continue
		}

		if fieldType.Anonymous && structField.Kind() == reflect.Struct {
			if bindError := context.bindPathParameters(structField); bindError != nil {
				return bindError
			}
			continue
		}

		fieldName := strings.Split(fieldType.Tag.Get("param"), ",")[0]
		if fieldName == "" || fieldName == "-" {
			continue
		}

		parameterValue := context.PathParameter(fieldName)
		if parameterValue == "" {
			continue
		}

		if fieldError := setFieldValue(structField, []string{parameterValue}); fieldError != nil {
			return fmt.Errorf("field %s: %w", fieldName, fieldError)
		}
	}
	return nil
}

func (context *Context) Validate(targetValue any) error {
	if context.Validator == nil {
		return nil
	}
	if validationError := context.Validator.Validate(targetValue); validationError != nil {
		return ValidationHTTPError(validationError)
	}
	return nil
}

func (context *Context) bindJSONContent(destination any) error {
	context.Request.Body = http.MaxBytesReader(context.Writer, context.Request.Body, context.MaxBodyBytes)

	jsonDecoder := json.NewDecoder(context.Request.Body)
	jsonDecoder.DisallowUnknownFields()

	if decodeError := jsonDecoder.Decode(destination); decodeError != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(decodeError, &maxBytesError) {
			return NewHTTPError(http.StatusRequestEntityTooLarge, "Request body is too large", decodeError)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid JSON request body", decodeError)
	}

	var extraContent any
	if decodeError := jsonDecoder.Decode(&extraContent); !errors.Is(decodeError, io.EOF) {
		if decodeError == nil {
			return NewHTTPError(http.StatusBadRequest, "Request body must contain one JSON value", nil)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid JSON request body", decodeError)
	}

	return nil
}

func (context *Context) bindFormData(destination any) error {
	context.Request.Body = http.MaxBytesReader(context.Writer, context.Request.Body, context.MaxBodyBytes)
	if parseError := context.Request.ParseForm(); parseError != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(parseError, &maxBytesError) {
			return NewHTTPError(http.StatusRequestEntityTooLarge, "Request body is too large", parseError)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid form body", parseError)
	}

	if bindError := bindURLValues(destination, context.Request.PostForm, "form"); bindError != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid form values", bindError)
	}
	return nil
}

func (context *Context) bindMultipartFormData(destination any) error {
	context.Request.Body = http.MaxBytesReader(context.Writer, context.Request.Body, context.MaxBodyBytes)
	if parseError := context.Request.ParseMultipartForm(context.MaxMultipartMemory); parseError != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(parseError, &maxBytesError) {
			return NewHTTPError(http.StatusRequestEntityTooLarge, "Request body is too large", parseError)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid multipart form", parseError)
	}

	if context.Request.MultipartForm == nil {
		return NewHTTPError(http.StatusBadRequest, "Multipart form is missing", nil)
	}
	if bindError := bindURLValues(destination, context.Request.MultipartForm.Value, "form"); bindError != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid multipart values", bindError)
	}
	return nil
}

func bindURLValues(destination any, urlValues url.Values, tagName string) error {
	targetValue := reflect.ValueOf(destination)
	if targetValue.Kind() != reflect.Pointer || targetValue.IsNil() {
		return errors.New("destination must be a non-nil pointer")
	}

	targetValue = targetValue.Elem()
	if targetValue.Kind() != reflect.Struct {
		return errors.New("destination must point to a struct")
	}

	return bindStructFields(targetValue, urlValues, tagName)
}

func bindStructFields(targetValue reflect.Value, urlValues url.Values, tagName string) error {
	structType := targetValue.Type()

	for fieldIndex := 0; fieldIndex < targetValue.NumField(); fieldIndex++ {
		structField := targetValue.Field(fieldIndex)
		fieldType := structType.Field(fieldIndex)
		if fieldType.PkgPath != "" || !structField.CanSet() {
			continue
		}

		if fieldType.Anonymous && structField.Kind() == reflect.Struct {
			if bindError := bindStructFields(structField, urlValues, tagName); bindError != nil {
				return bindError
			}
			continue
		}

		fieldName := strings.Split(fieldType.Tag.Get(tagName), ",")[0]
		if fieldName == "-" {
			continue
		}
		if fieldName == "" {
			fieldName = strings.Split(fieldType.Tag.Get("form"), ",")[0]
		}
		if fieldName == "" || fieldName == "-" {
			fieldName = lowerFirstLetter(fieldType.Name)
		}

		rawValues, valueExists := urlValues[fieldName]
		if !valueExists {
			continue
		}

		if fieldError := setFieldValue(structField, rawValues); fieldError != nil {
			return fmt.Errorf("field %s: %w", fieldName, fieldError)
		}
	}
	return nil
}

func setFieldValue(structField reflect.Value, rawValues []string) error {
	if structField.Kind() == reflect.Pointer {
		if structField.IsNil() {
			structField.Set(reflect.New(structField.Type().Elem()))
		}
		return setFieldValue(structField.Elem(), rawValues)
	}

	if structField.CanAddr() {
		if textUnmarshaler, isUnmarshaler := structField.Addr().Interface().(encoding.TextUnmarshaler); isUnmarshaler {
			if len(rawValues) == 0 {
				return nil
			}
			return textUnmarshaler.UnmarshalText([]byte(rawValues[0]))
		}
	}

	if structField.Kind() == reflect.Slice {
		sliceValue := reflect.MakeSlice(structField.Type(), 0, len(rawValues))
		for _, rawString := range rawValues {
			itemValue := reflect.New(structField.Type().Elem()).Elem()
			if setFieldError := setFieldValue(itemValue, []string{rawString}); setFieldError != nil {
				return setFieldError
			}
			sliceValue = reflect.Append(sliceValue, itemValue)
		}
		structField.Set(sliceValue)
		return nil
	}

	if len(rawValues) == 0 {
		return nil
	}
	return setScalarValue(structField, rawValues[0])
}

func setScalarValue(structField reflect.Value, rawString string) error {
	if structField.Type() == reflect.TypeOf(time.Time{}) {
		parsedTime, parseError := time.Parse(time.RFC3339, rawString)
		if parseError != nil {
			return fmt.Errorf("must use RFC3339 time: %w", parseError)
		}
		structField.Set(reflect.ValueOf(parsedTime))
		return nil
	}

	switch structField.Kind() {
	case reflect.String:
		structField.SetString(rawString)
	case reflect.Bool:
		booleanValue, parseError := strconv.ParseBool(rawString)
		if parseError != nil {
			return parseError
		}
		structField.SetBool(booleanValue)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		integerValue, parseError := strconv.ParseInt(rawString, 10, structField.Type().Bits())
		if parseError != nil {
			return parseError
		}
		structField.SetInt(integerValue)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		unsignedIntegerValue, parseError := strconv.ParseUint(rawString, 10, structField.Type().Bits())
		if parseError != nil {
			return parseError
		}
		structField.SetUint(unsignedIntegerValue)
	case reflect.Float32, reflect.Float64:
		floatValue, parseError := strconv.ParseFloat(rawString, structField.Type().Bits())
		if parseError != nil {
			return parseError
		}
		structField.SetFloat(floatValue)
	default:
		return fmt.Errorf("unsupported type %s", structField.Type())
	}
	return nil
}

func lowerFirstLetter(stringValue string) string {
	if stringValue == "" {
		return stringValue
	}
	return strings.ToLower(stringValue[:1]) + stringValue[1:]
}
