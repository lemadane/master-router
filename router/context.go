package router

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

var ErrResponseCommitted = errors.New("HTTP response has already been committed")

type Context struct {
	Writer    http.ResponseWriter
	Request   *http.Request
	Renderer  Renderer
	Validator Validator
	Mode      ResponseMode

	DefaultAutoMode    ResponseMode
	MaxBodyBytes       int64
	MaxMultipartMemory int64

	response *responseWriter
}

func (context *Context) PathParameter(parameterName string) string {
	return context.Request.PathValue(parameterName)
}

func (context *Context) Query(parameterName string) string {
	return context.Request.URL.Query().Get(parameterName)
}

func (context *Context) FormValue(parameterName string) string {
	return context.Request.FormValue(parameterName)
}

func (context *Context) IsHTMX() bool {
	context.Writer.Header().Add("Vary", "HX-Request")
	return strings.EqualFold(context.Request.Header.Get("HX-Request"), "true")
}

func (context *Context) IsBoostedHTMX() bool {
	context.Writer.Header().Add("Vary", "HX-Boosted")
	return strings.EqualFold(context.Request.Header.Get("HX-Boosted"), "true")
}

// HXTrigger sets the HX-Trigger response header.
func (context *Context) HXTrigger(eventName string) {
	context.Writer.Header().Set("HX-Trigger", eventName)
}

// HXTriggerJSON sets the HX-Trigger response header using a JSON-encoded value.
func (context *Context) HXTriggerJSON(eventData any) error {
	encodedData, marshalError := json.Marshal(eventData)
	if marshalError != nil {
		return marshalError
	}
	context.Writer.Header().Set("HX-Trigger", string(encodedData))
	return nil
}

// HXTriggerAfterSettle sets the HX-Trigger-After-Settle response header.
func (context *Context) HXTriggerAfterSettle(eventName string) {
	context.Writer.Header().Set("HX-Trigger-After-Settle", eventName)
}

// HXTriggerAfterSettleJSON sets the HX-Trigger-After-Settle response header using a JSON-encoded value.
func (context *Context) HXTriggerAfterSettleJSON(eventData any) error {
	encodedData, marshalError := json.Marshal(eventData)
	if marshalError != nil {
		return marshalError
	}
	context.Writer.Header().Set("HX-Trigger-After-Settle", string(encodedData))
	return nil
}

// HXTriggerAfterSwap sets the HX-Trigger-After-Swap response header.
func (context *Context) HXTriggerAfterSwap(eventName string) {
	context.Writer.Header().Set("HX-Trigger-After-Swap", eventName)
}

// HXTriggerAfterSwapJSON sets the HX-Trigger-After-Swap response header using a JSON-encoded value.
func (context *Context) HXTriggerAfterSwapJSON(eventData any) error {
	encodedData, marshalError := json.Marshal(eventData)
	if marshalError != nil {
		return marshalError
	}
	context.Writer.Header().Set("HX-Trigger-After-Swap", string(encodedData))
	return nil
}

// HXRefresh sets the HX-Refresh response header to trigger a full page refresh.
func (context *Context) HXRefresh() {
	context.Writer.Header().Set("HX-Refresh", "true")
}

// HXPushURL sets the HX-Push-Url response header to push a new URL into history.
func (context *Context) HXPushURL(targetURL string) {
	context.Writer.Header().Set("HX-Push-Url", targetURL)
}

// HXReplaceURL sets the HX-Replace-Url response header to replace the current URL in history.
func (context *Context) HXReplaceURL(targetURL string) {
	context.Writer.Header().Set("HX-Replace-Url", targetURL)
}

// HXReswap sets the HX-Reswap response header to control how the response is swapped.
func (context *Context) HXReswap(swapOption string) {
	context.Writer.Header().Set("HX-Reswap", swapOption)
}

// HXRetarget sets the HX-Retarget response header to update the target element.
func (context *Context) HXRetarget(targetElement string) {
	context.Writer.Header().Set("HX-Retarget", targetElement)
}

// HXReselect sets the HX-Reselect response header to choose a specific part of the response.
func (context *Context) HXReselect(targetSelector string) {
	context.Writer.Header().Set("HX-Reselect", targetSelector)
}

// HXLocation sets the HX-Location response header to trigger a client-side redirect.
func (context *Context) HXLocation(locationURL string) {
	context.Writer.Header().Set("HX-Location", locationURL)
}

// HXLocationJSON sets the HX-Location response header with options using a JSON-encoded value.
func (context *Context) HXLocationJSON(locationData any) error {
	encodedData, marshalError := json.Marshal(locationData)
	if marshalError != nil {
		return marshalError
	}
	context.Writer.Header().Set("HX-Location", string(encodedData))
	return nil
}

func (context *Context) Committed() bool {
	return context.response != nil && context.response.committed
}

func (context *Context) Status() int {
	if context.response == nil {
		return http.StatusOK
	}
	return context.response.status
}

func (context *Context) JSON(statusCode int, responseValue any) error {
	var responseBuffer bytes.Buffer
	jsonEncoder := json.NewEncoder(&responseBuffer)
	jsonEncoder.SetEscapeHTML(false)
	if encodeError := jsonEncoder.Encode(responseValue); encodeError != nil {
		return fmt.Errorf("encode JSON response: %w", encodeError)
	}
	return context.writeResponse(statusCode, "application/json; charset=utf-8", responseBuffer.Bytes())
}

func (context *Context) View(statusCode int, templateName string, templateData any) error {
	if context.Renderer == nil {
		return errors.New("no HTML renderer is configured")
	}

	var responseBuffer bytes.Buffer
	if renderError := context.Renderer.Render(&responseBuffer, templateName, templateData); renderError != nil {
		return fmt.Errorf("render template %q: %w", templateName, renderError)
	}
	return context.writeResponse(statusCode, "text/html; charset=utf-8", responseBuffer.Bytes())
}

func (context *Context) HTML(statusCode int, htmlContent string) error {
	return context.writeResponse(statusCode, "text/html; charset=utf-8", []byte(htmlContent))
}

func (context *Context) Text(statusCode int, textContent string) error {
	return context.writeResponse(statusCode, "text/plain; charset=utf-8", []byte(textContent))
}

// Respond emits JSON or rendered HTML according to the route mode. Auto mode
// honors HX-Request first, then the Accept header, then DefaultAutoMode.
func (context *Context) Respond(statusCode int, templateName string, responseData any) error {
	switch context.Mode {
	case ResponseJSON:
		return context.JSON(statusCode, responseData)
	case ResponseHTML:
		return context.View(statusCode, templateName, responseData)
	case ResponseAuto:
		context.Writer.Header().Add("Vary", "Accept")
		if context.IsHTMX() {
			return context.View(statusCode, templateName, responseData)
		}

		acceptHeader := strings.TrimSpace(context.Request.Header.Get("Accept"))
		if acceptHeader == "" || acceptHeader == "*/*" {
			if context.DefaultAutoMode == ResponseJSON {
				return context.JSON(statusCode, responseData)
			}
			return context.View(statusCode, templateName, responseData)
		}

		offeredMediaTypes := []string{"text/html", "application/json"}
		if context.DefaultAutoMode == ResponseJSON {
			offeredMediaTypes = []string{"application/json", "text/html"}
		}
		selectedMediaType := negotiateMediaType(acceptHeader, offeredMediaTypes...)
		switch selectedMediaType {
		case "application/json":
			return context.JSON(statusCode, responseData)
		case "text/html":
			return context.View(statusCode, templateName, responseData)
		default:
			return NewHTTPError(http.StatusNotAcceptable, "No acceptable response representation", nil)
		}
	default:
		return errors.New("unsupported response mode")
	}
}

func (context *Context) Redirect(statusCode int, locationURL string) error {
	if context.Committed() {
		return ErrResponseCommitted
	}
	http.Redirect(context.Writer, context.Request, locationURL, statusCode)
	return nil
}

func (context *Context) NoContent(statusCode int) error {
	if context.Committed() {
		return ErrResponseCommitted
	}
	context.Writer.WriteHeader(statusCode)
	return nil
}

func (context *Context) HXRedirect(locationURL string) error {
	if context.Committed() {
		return ErrResponseCommitted
	}
	context.Writer.Header().Set("HX-Redirect", locationURL)
	context.Writer.WriteHeader(http.StatusNoContent)
	return nil
}

func (context *Context) writeResponse(statusCode int, contentType string, responseBody []byte) error {
	if context.Committed() {
		return ErrResponseCommitted
	}
	if context.Writer.Header().Get("Content-Type") == "" {
		context.Writer.Header().Set("Content-Type", contentType)
	}
	context.Writer.WriteHeader(statusCode)
	_, writeError := context.Writer.Write(responseBody)
	return writeError
}
