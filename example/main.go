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

func (r TemplateRenderer) Render(w io.Writer, templateName string, data any) error {
	return r.templates.ExecuteTemplate(w, templateName, data)
}

var users = map[string]User{
	"usr-001": {ID: "usr-001", Name: "Lemuel Adane", Email: "lemuel@example.com"},
}

func main() {
	templates := template.Must(template.ParseGlob("example/templates/*.html"))

	config := router.DefaultConfig()
	config.Renderer = TemplateRenderer{templates: templates}
	config.ErrorView = "error.html"

	app := router.New(config)
	app.Use(
		router.RequestID("X-Request-ID"),
		router.AccessLog(slog.Default()),
		router.SecurityHeaders(router.DefaultSecurityHeaders()),
	)

	api := app.Group("/api/v1")
	api.API(http.MethodGet, "/users/{id}", showUser)
	api.API(http.MethodPost, "/users", createUser)

	app.MVC(http.MethodGet, "/users/{id}", showUser)
	app.Auto(http.MethodGet, "/smart/users/{id}", showUser)
	app.MVC(http.MethodPost, "/users", createUser)

	app.Static("/assets", os.DirFS("example/static"), router.StaticOptions{
		CacheControl: "public, max-age=3600",
	})

	log.Println("listening on http://localhost:3000")
	log.Fatal(app.Run(":3000"))
}

func showUser(ctx *router.Context) error {
	user, exists := users[ctx.Param("id")]
	if !exists {
		return router.NewHTTPError(http.StatusNotFound, "User not found", nil)
	}

	templateName := "user.html"
	if ctx.IsHTMX() {
		templateName = "user-card.html"
	}
	return ctx.Respond(http.StatusOK, templateName, user)
}

func createUser(ctx *router.Context) error {
	var input CreateUserRequest
	if err := ctx.Bind(&input); err != nil {
		return err
	}

	user := User{
		ID:    "usr-002",
		Name:  input.Name,
		Email: input.Email,
	}
	users[user.ID] = user

	if ctx.Mode == router.ResponseHTML {
		return ctx.Redirect(http.StatusSeeOther, "/users/"+user.ID)
	}
	return ctx.Respond(http.StatusCreated, "user.html", user)
}
