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
func (c *Context) Bind(destination any) error {
	if destination == nil {
		return NewHTTPError(http.StatusBadRequest, "Binding destination is required", nil)
	}

	contentType := c.Request.Header.Get("Content-Type")
	mediaType := ""
	if contentType != "" {
		parsed, _, err := mime.ParseMediaType(contentType)
		if err != nil {
			return NewHTTPError(http.StatusBadRequest, "Invalid Content-Type header", err)
		}
		mediaType = parsed
	}

	switch mediaType {
	case "application/json", "application/problem+json":
		if err := c.bindJSON(destination); err != nil {
			return err
		}
	case "application/x-www-form-urlencoded", "":
		if err := c.bindForm(destination); err != nil {
			return err
		}
	case "multipart/form-data":
		if err := c.bindMultipart(destination); err != nil {
			return err
		}
	default:
		return NewHTTPError(
			http.StatusUnsupportedMediaType,
			"Unsupported request Content-Type",
			nil,
		)
	}

	return c.Validate(destination)
}

// BindQuery decodes URL query parameters and validates the destination.
func (c *Context) BindQuery(destination any) error {
	if err := bindValues(destination, c.Request.URL.Query(), "query"); err != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid query parameters", err)
	}
	return c.Validate(destination)
}

// BindParams decodes path parameters and validates the destination.
func (c *Context) BindParams(destination any) error {
	target := reflect.ValueOf(destination)
	if target.Kind() != reflect.Pointer || target.IsNil() {
		return errors.New("destination must be a non-nil pointer")
	}

	target = target.Elem()
	if target.Kind() != reflect.Struct {
		return errors.New("destination must point to a struct")
	}

	if err := c.bindParams(target); err != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid path parameters", err)
	}
	return c.Validate(destination)
}

func (c *Context) bindParams(target reflect.Value) error {
	typ := target.Type()
	for i := 0; i < target.NumField(); i++ {
		field := target.Field(i)
		fieldType := typ.Field(i)
		if fieldType.PkgPath != "" || !field.CanSet() {
			continue
		}

		if fieldType.Anonymous && field.Kind() == reflect.Struct {
			if err := c.bindParams(field); err != nil {
				return err
			}
			continue
		}

		name := strings.Split(fieldType.Tag.Get("param"), ",")[0]
		if name == "" || name == "-" {
			continue
		}

		val := c.Param(name)
		if val == "" {
			continue
		}

		if err := setField(field, []string{val}); err != nil {
			return fmt.Errorf("field %s: %w", name, err)
		}
	}
	return nil
}

func (c *Context) Validate(value any) error {
	if c.Validator == nil {
		return nil
	}
	if err := c.Validator.Validate(value); err != nil {
		return ValidationHTTPError(err)
	}
	return nil
}

func (c *Context) bindJSON(destination any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, c.MaxBodyBytes)

	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(destination); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return NewHTTPError(http.StatusRequestEntityTooLarge, "Request body is too large", err)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid JSON request body", err)
	}

	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return NewHTTPError(http.StatusBadRequest, "Request body must contain one JSON value", nil)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid JSON request body", err)
	}

	return nil
}

func (c *Context) bindForm(destination any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, c.MaxBodyBytes)
	if err := c.Request.ParseForm(); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return NewHTTPError(http.StatusRequestEntityTooLarge, "Request body is too large", err)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid form body", err)
	}

	if err := bindValues(destination, c.Request.PostForm, "form"); err != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid form values", err)
	}
	return nil
}

func (c *Context) bindMultipart(destination any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, c.MaxBodyBytes)
	if err := c.Request.ParseMultipartForm(c.MaxMultipartMemory); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return NewHTTPError(http.StatusRequestEntityTooLarge, "Request body is too large", err)
		}
		return NewHTTPError(http.StatusBadRequest, "Invalid multipart form", err)
	}

	if c.Request.MultipartForm == nil {
		return NewHTTPError(http.StatusBadRequest, "Multipart form is missing", nil)
	}
	if err := bindValues(destination, c.Request.MultipartForm.Value, "form"); err != nil {
		return NewHTTPError(http.StatusBadRequest, "Invalid multipart values", err)
	}
	return nil
}

func bindValues(destination any, values url.Values, tagName string) error {
	target := reflect.ValueOf(destination)
	if target.Kind() != reflect.Pointer || target.IsNil() {
		return errors.New("destination must be a non-nil pointer")
	}

	target = target.Elem()
	if target.Kind() != reflect.Struct {
		return errors.New("destination must point to a struct")
	}

	return bindStruct(target, values, tagName)
}

func bindStruct(target reflect.Value, values url.Values, tagName string) error {
	typ := target.Type()

	for i := 0; i < target.NumField(); i++ {
		field := target.Field(i)
		fieldType := typ.Field(i)
		if fieldType.PkgPath != "" || !field.CanSet() {
			continue
		}

		if fieldType.Anonymous && field.Kind() == reflect.Struct {
			if err := bindStruct(field, values, tagName); err != nil {
				return err
			}
			continue
		}

		name := strings.Split(fieldType.Tag.Get(tagName), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = strings.Split(fieldType.Tag.Get("form"), ",")[0]
		}
		if name == "" || name == "-" {
			name = lowerFirst(fieldType.Name)
		}

		rawValues, exists := values[name]
		if !exists {
			continue
		}

		if err := setField(field, rawValues); err != nil {
			return fmt.Errorf("field %s: %w", name, err)
		}
	}
	return nil
}

func setField(field reflect.Value, values []string) error {
	if field.Kind() == reflect.Pointer {
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		return setField(field.Elem(), values)
	}

	if field.CanAddr() {
		if unmarshaler, ok := field.Addr().Interface().(encoding.TextUnmarshaler); ok {
			if len(values) == 0 {
				return nil
			}
			return unmarshaler.UnmarshalText([]byte(values[0]))
		}
	}

	if field.Kind() == reflect.Slice {
		slice := reflect.MakeSlice(field.Type(), 0, len(values))
		for _, raw := range values {
			item := reflect.New(field.Type().Elem()).Elem()
			if err := setField(item, []string{raw}); err != nil {
				return err
			}
			slice = reflect.Append(slice, item)
		}
		field.Set(slice)
		return nil
	}

	if len(values) == 0 {
		return nil
	}
	return setScalar(field, values[0])
}

func setScalar(field reflect.Value, raw string) error {
	if field.Type() == reflect.TypeOf(time.Time{}) {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return fmt.Errorf("must use RFC3339 time: %w", err)
		}
		field.Set(reflect.ValueOf(parsed))
		return nil
	}

	switch field.Kind() {
	case reflect.String:
		field.SetString(raw)
	case reflect.Bool:
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		field.SetBool(value)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value, err := strconv.ParseInt(raw, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetInt(value)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value, err := strconv.ParseUint(raw, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetUint(value)
	case reflect.Float32, reflect.Float64:
		value, err := strconv.ParseFloat(raw, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetFloat(value)
	default:
		return fmt.Errorf("unsupported type %s", field.Type())
	}
	return nil
}

func lowerFirst(value string) string {
	if value == "" {
		return value
	}
	return strings.ToLower(value[:1]) + value[1:]
}
