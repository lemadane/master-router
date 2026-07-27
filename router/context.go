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

func (c *Context) Param(name string) string {
	return c.Request.PathValue(name)
}

func (c *Context) Query(name string) string {
	return c.Request.URL.Query().Get(name)
}

func (c *Context) FormValue(name string) string {
	return c.Request.FormValue(name)
}

func (c *Context) IsHTMX() bool {
	c.Writer.Header().Add("Vary", "HX-Request")
	return strings.EqualFold(c.Request.Header.Get("HX-Request"), "true")
}

func (c *Context) IsBoostedHTMX() bool {
	c.Writer.Header().Add("Vary", "HX-Boosted")
	return strings.EqualFold(c.Request.Header.Get("HX-Boosted"), "true")
}

// HXTrigger sets the HX-Trigger response header.
func (c *Context) HXTrigger(event string) {
	c.Writer.Header().Set("HX-Trigger", event)
}

// HXTriggerJSON sets the HX-Trigger response header using a JSON-encoded value.
func (c *Context) HXTriggerJSON(events any) error {
	data, err := json.Marshal(events)
	if err != nil {
		return err
	}
	c.Writer.Header().Set("HX-Trigger", string(data))
	return nil
}

// HXTriggerAfterSettle sets the HX-Trigger-After-Settle response header.
func (c *Context) HXTriggerAfterSettle(event string) {
	c.Writer.Header().Set("HX-Trigger-After-Settle", event)
}

// HXTriggerAfterSettleJSON sets the HX-Trigger-After-Settle response header using a JSON-encoded value.
func (c *Context) HXTriggerAfterSettleJSON(events any) error {
	data, err := json.Marshal(events)
	if err != nil {
		return err
	}
	c.Writer.Header().Set("HX-Trigger-After-Settle", string(data))
	return nil
}

// HXTriggerAfterSwap sets the HX-Trigger-After-Swap response header.
func (c *Context) HXTriggerAfterSwap(event string) {
	c.Writer.Header().Set("HX-Trigger-After-Swap", event)
}

// HXTriggerAfterSwapJSON sets the HX-Trigger-After-Swap response header using a JSON-encoded value.
func (c *Context) HXTriggerAfterSwapJSON(events any) error {
	data, err := json.Marshal(events)
	if err != nil {
		return err
	}
	c.Writer.Header().Set("HX-Trigger-After-Swap", string(data))
	return nil
}

// HXRefresh sets the HX-Refresh response header to trigger a full page refresh.
func (c *Context) HXRefresh() {
	c.Writer.Header().Set("HX-Refresh", "true")
}

// HXPushURL sets the HX-Push-Url response header to push a new URL into history.
func (c *Context) HXPushURL(url string) {
	c.Writer.Header().Set("HX-Push-Url", url)
}

// HXReplaceURL sets the HX-Replace-Url response header to replace the current URL in history.
func (c *Context) HXReplaceURL(url string) {
	c.Writer.Header().Set("HX-Replace-Url", url)
}

// HXReswap sets the HX-Reswap response header to control how the response is swapped.
func (c *Context) HXReswap(swap string) {
	c.Writer.Header().Set("HX-Reswap", swap)
}

// HXRetarget sets the HX-Retarget response header to update the target element.
func (c *Context) HXRetarget(target string) {
	c.Writer.Header().Set("HX-Retarget", target)
}

// HXReselect sets the HX-Reselect response header to choose a specific part of the response.
func (c *Context) HXReselect(selector string) {
	c.Writer.Header().Set("HX-Reselect", selector)
}

// HXLocation sets the HX-Location response header to trigger a client-side redirect.
func (c *Context) HXLocation(location string) {
	c.Writer.Header().Set("HX-Location", location)
}

// HXLocationJSON sets the HX-Location response header with options using a JSON-encoded value.
func (c *Context) HXLocationJSON(location any) error {
	data, err := json.Marshal(location)
	if err != nil {
		return err
	}
	c.Writer.Header().Set("HX-Location", string(data))
	return nil
}

func (c *Context) Committed() bool {
	return c.response != nil && c.response.committed
}

func (c *Context) Status() int {
	if c.response == nil {
		return http.StatusOK
	}
	return c.response.status
}

func (c *Context) JSON(status int, value any) error {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("encode JSON response: %w", err)
	}
	return c.write(status, "application/json; charset=utf-8", buffer.Bytes())
}

func (c *Context) View(status int, templateName string, data any) error {
	if c.Renderer == nil {
		return errors.New("no HTML renderer is configured")
	}

	var buffer bytes.Buffer
	if err := c.Renderer.Render(&buffer, templateName, data); err != nil {
		return fmt.Errorf("render template %q: %w", templateName, err)
	}
	return c.write(status, "text/html; charset=utf-8", buffer.Bytes())
}

func (c *Context) HTML(status int, html string) error {
	return c.write(status, "text/html; charset=utf-8", []byte(html))
}

func (c *Context) Text(status int, text string) error {
	return c.write(status, "text/plain; charset=utf-8", []byte(text))
}

// Respond emits JSON or rendered HTML according to the route mode. Auto mode
// honors HX-Request first, then the Accept header, then DefaultAutoMode.
func (c *Context) Respond(status int, templateName string, data any) error {
	switch c.Mode {
	case ResponseJSON:
		return c.JSON(status, data)
	case ResponseHTML:
		return c.View(status, templateName, data)
	case ResponseAuto:
		c.Writer.Header().Add("Vary", "Accept")
		if c.IsHTMX() {
			return c.View(status, templateName, data)
		}

		accept := strings.TrimSpace(c.Request.Header.Get("Accept"))
		if accept == "" || accept == "*/*" {
			if c.DefaultAutoMode == ResponseJSON {
				return c.JSON(status, data)
			}
			return c.View(status, templateName, data)
		}

		offered := []string{"text/html", "application/json"}
		if c.DefaultAutoMode == ResponseJSON {
			offered = []string{"application/json", "text/html"}
		}
		selected := negotiate(accept, offered...)
		switch selected {
		case "application/json":
			return c.JSON(status, data)
		case "text/html":
			return c.View(status, templateName, data)
		default:
			return NewHTTPError(http.StatusNotAcceptable, "No acceptable response representation", nil)
		}
	default:
		return errors.New("unsupported response mode")
	}
}

func (c *Context) Redirect(status int, location string) error {
	if c.Committed() {
		return ErrResponseCommitted
	}
	http.Redirect(c.Writer, c.Request, location, status)
	return nil
}

func (c *Context) NoContent(status int) error {
	if c.Committed() {
		return ErrResponseCommitted
	}
	c.Writer.WriteHeader(status)
	return nil
}

func (c *Context) HXRedirect(location string) error {
	if c.Committed() {
		return ErrResponseCommitted
	}
	c.Writer.Header().Set("HX-Redirect", location)
	c.Writer.WriteHeader(http.StatusNoContent)
	return nil
}

func (c *Context) write(status int, contentType string, body []byte) error {
	if c.Committed() {
		return ErrResponseCommitted
	}
	if c.Writer.Header().Get("Content-Type") == "" {
		c.Writer.Header().Set("Content-Type", contentType)
	}
	c.Writer.WriteHeader(status)
	_, err := c.Writer.Write(body)
	return err
}
