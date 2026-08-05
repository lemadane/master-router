package main

import (
	"html/template"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/lemadane/master-router/router"
)

type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type CreateUserRequest struct {
	Name  string `json:"name" form:"name" validate:"required,min=3,max=80"`
	Email string `json:"email" form:"email" validate:"required,email"`
}

type TemplateRenderer struct {
	templates *template.Template
}

func (renderer TemplateRenderer) Render(writer io.Writer, templateName string, data any) error {
	return renderer.templates.ExecuteTemplate(writer, templateName, data)
}

var userDatabase = map[string]User{
	"usr-001": {ID: "usr-001", Name: "Lemuel Adane", Email: "lemuel@example.com"},
}

func main() {
	parsedTemplates := template.Must(template.ParseGlob("example/templates/*.html"))

	configuration := router.DefaultConfig()
	configuration.Renderer = TemplateRenderer{templates: parsedTemplates}
	configuration.ErrorView = "error.html"

	application := router.New(configuration)
	application.Use(
		router.RequestID("X-Request-ID"),
		router.AccessLog(slog.Default()),
		router.SecurityHeaders(router.DefaultSecurityHeaders()),
	)

	apiGroup := application.Group("/api/v1")
	apiGroup.API(http.MethodGet, "/users/{id}", showUser)
	apiGroup.API(http.MethodPost, "/users", createUser)

	application.MVC(http.MethodGet, "/users/{id}", showUser)
	application.Auto(http.MethodGet, "/smart/users/{id}", showUser)
	application.MVC(http.MethodPost, "/users", createUser)

	application.Static("/assets", os.DirFS("example/static"), router.StaticOptions{
		CacheControl: "public, max-age=3600",
	})

	log.Println("listening on http://localhost:3000")
	log.Fatal(application.Run(":3000"))
}

func showUser(context *router.Context) error {
	userObject, userExists := userDatabase[context.PathParameter("id")]
	if !userExists {
		return router.NewHTTPError(http.StatusNotFound, "User not found", nil)
	}

	templateName := "user.html"
	if context.IsHTMX() {
		templateName = "user-card.html"
	}
	return context.Respond(http.StatusOK, templateName, userObject)
}

func createUser(context *router.Context) error {
	var createRequest CreateUserRequest
	if bindError := context.Bind(&createRequest); bindError != nil {
		return bindError
	}

	userObject := User{
		ID:    "usr-002",
		Name:  createRequest.Name,
		Email: createRequest.Email,
	}
	userDatabase[userObject.ID] = userObject

	if context.Mode == router.ResponseHTML {
		return context.Redirect(http.StatusSeeOther, "/users/"+userObject.ID)
	}
	return context.Respond(http.StatusCreated, "user.html", userObject)
}
