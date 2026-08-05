# MasterRouter Comprehensive Tutorial

A step-by-step guide to building web applications using **MasterRouter** in Go. MasterRouter is a lightweight, `net/http`-compatible hybrid router designed for REST APIs, MVC web applications (`html/template`, `PTEGo`, `templ`), HTMX dynamic frontends, and content-negotiated endpoints.

---

## Table of Contents

1. [Accessing & Installing MasterRouter](#1-accessing--installing-masterrouter)
2. [Core Architecture & Concepts](#2-core-architecture--concepts)
3. [Step 1: Building a REST API (Full CRUD)](#3-step-1-building-a-rest-api-full-crud)
4. [Step 2: HTML Template Project (html/template CRUD)](#4-step-2-html-template-project-htmltemplate-crud)
5. [Step 3: Templ Component Project (templ CRUD)](#5-step-3-templ-component-project-templ-crud)
6. [Step 4: HTMX Dynamic Frontend Project (HTMX CRUD)](#6-step-4-htmx-dynamic-frontend-project-htmx-crud)
7. [Step 5: PTEGo Template Engine Project (PTEGo CRUD)](#7-step-5-ptego-template-engine-project-ptego-crud)
8. [Middleware & Graceful Shutdown](#8-middleware--graceful-shutdown)

---

## 1. Accessing & Installing MasterRouter

MasterRouter is hosted on GitHub at `github.com/lemadane/master-router`.

### Prerequisites
- **Go 1.22** or newer (MasterRouter takes advantage of Go 1.22's enhanced `net/http.ServeMux` pattern matching).

### Installation

Add MasterRouter to your Go project using `go get`:

```bash
go get github.com/lemadane/master-router/router
```

Import it in your Go code:

```go
import "github.com/lemadane/master-router/router"
```

---

## 2. Core Architecture & Concepts

### Key Structs & Interfaces

- **`router.Router`**: The primary router instance that implements `http.Handler`.
- **`router.Config`**: Central configuration object controlling timeouts, max body size, validation, error handlers, and trailing slash policy.
- **`router.Context`**: Wraps `http.ResponseWriter` and `*http.Request` to provide convenient helper methods for binding, rendering, and header manipulation.
- **`router.Renderer`**: Interface for template rendering (`Render(writer io.Writer, templateName string, data any) error`).
- **`router.Validator`**: Interface for struct tag validation.

---

## 3. Step 1: Building a REST API (Full CRUD)

This example demonstrates a complete RESTful API serving JSON resources with request body binding, struct tag validation, and custom error handling.

### Go Code (`main.go`)

```go
package main

import (
	"log"
	"net/http"
	"sync"

	"github.com/lemadane/master-router/router"
)

// Product model
type Product struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	SKU   string  `json:"sku"`
}

// Request DTOs with validation rules
type CreateProductRequest struct {
	Name  string  `json:"name" validate:"required,min=2,max=100"`
	Price float64 `json:"price" validate:"required,min=0.01"`
	SKU   string  `json:"sku" validate:"required,min=3,max=20"`
}

type UpdateProductRequest struct {
	Name  string  `json:"name" validate:"omitempty,min=2,max=100"`
	Price float64 `json:"price" validate:"omitempty,min=0.01"`
	SKU   string  `json:"sku" validate:"omitempty,min=3,max=20"`
}

type ProductQuery struct {
	MinPrice float64 `query:"min_price" validate:"omitempty,min=0"`
}

// In-memory product repository
type ProductRepository struct {
	mu       sync.RWMutex
	products map[string]Product
}

func main() {
	repo := &ProductRepository{
		products: map[string]Product{
			"prod-1": {ID: "prod-1", Name: "Laptop", Price: 999.99, SKU: "LPT-001"},
		},
	}

	configuration := router.DefaultConfig()
	application := router.New(configuration)

	// Apply standard middleware
	application.Use(
		router.RequestID("X-Request-ID"),
		router.AccessLog(nil),
	)

	// Group REST API endpoints under /api/v1
	apiGroup := application.Group("/api/v1")
	{
		apiGroup.API(http.MethodPost, "/products", repo.CreateProduct)
		apiGroup.API(http.MethodGet, "/products", repo.ListProducts)
		apiGroup.API(http.MethodGet, "/products/{id}", repo.GetProduct)
		apiGroup.API(http.MethodPut, "/products/{id}", repo.UpdateProduct)
		apiGroup.API(http.MethodDelete, "/products/{id}", repo.DeleteProduct)
	}

	log.Println("REST API Server running at http://localhost:8080")
	log.Fatal(application.Run(":8080"))
}

// CREATE
func (repo *ProductRepository) CreateProduct(context *router.Context) error {
	var createRequest CreateProductRequest
	if bindError := context.Bind(&createRequest); bindError != nil {
		return bindError
	}

	repo.mu.Lock()
	newID := "prod-" + string(rune(len(repo.products)+1+'0'))
	product := Product{
		ID:    newID,
		Name:  createRequest.Name,
		Price: createRequest.Price,
		SKU:   createRequest.SKU,
	}
	repo.products[newID] = product
	repo.mu.Unlock()

	return context.JSON(http.StatusCreated, product)
}

// READ (LIST)
func (repo *ProductRepository) ListProducts(context *router.Context) error {
	var queryParameters ProductQuery
	if bindError := context.BindQuery(&queryParameters); bindError != nil {
		return bindError
	}

	repo.mu.RLock()
	defer repo.mu.RUnlock()

	var resultList []Product
	for _, product := range repo.products {
		if queryParameters.MinPrice > 0 && product.Price < queryParameters.MinPrice {
			continue
		}
		resultList = append(resultList, product)
	}

	return context.JSON(http.StatusOK, resultList)
}

// READ (ONE)
func (repo *ProductRepository) GetProduct(context *router.Context) error {
	productID := context.PathParameter("id")

	repo.mu.RLock()
	product, productExists := repo.products[productID]
	repo.mu.RUnlock()

	if !productExists {
		return router.NewHTTPError(http.StatusNotFound, "Product not found", nil)
	}

	return context.JSON(http.StatusOK, product)
}

// UPDATE
func (repo *ProductRepository) UpdateProduct(context *router.Context) error {
	productID := context.PathParameter("id")

	var updateRequest UpdateProductRequest
	if bindError := context.Bind(&updateRequest); bindError != nil {
		return bindError
	}

	repo.mu.Lock()
	defer repo.mu.Unlock()

	product, productExists := repo.products[productID]
	if !productExists {
		return router.NewHTTPError(http.StatusNotFound, "Product not found", nil)
	}

	if updateRequest.Name != "" {
		product.Name = updateRequest.Name
	}
	if updateRequest.Price > 0 {
		product.Price = updateRequest.Price
	}
	if updateRequest.SKU != "" {
		product.SKU = updateRequest.SKU
	}

	repo.products[productID] = product
	return context.JSON(http.StatusOK, product)
}

// DELETE
func (repo *ProductRepository) DeleteProduct(context *router.Context) error {
	productID := context.PathParameter("id")

	repo.mu.Lock()
	defer repo.mu.Unlock()

	if _, productExists := repo.products[productID]; !productExists {
		return router.NewHTTPError(http.StatusNotFound, "Product not found", nil)
	}

	delete(repo.products, productID)
	return context.NoContent(http.StatusNoContent)
}
```

---

## 4. Step 2: HTML Template Project (`html/template` CRUD)

MasterRouter integrates seamlessly with Go's built-in `html/template` by implementing the `router.Renderer` interface.

### Renderer Implementation

```go
type HTMLTemplateRenderer struct {
	templates *template.Template
}

func (renderer HTMLTemplateRenderer) Render(writer io.Writer, templateName string, data any) error {
	return renderer.templates.ExecuteTemplate(writer, templateName, data)
}
```

### Full MVC CRUD Implementation

```go
package main

import (
	"html/template"
	"io"
	"log"
	"net/http"
	"sync"

	"github.com/lemadane/master-router/router"
)

type Article struct {
	ID      string
	Title   string
	Content string
}

type ArticleForm struct {
	Title   string `form:"title" validate:"required,min=3"`
	Content string `form:"content" validate:"required,min=5"`
}

type ArticleStore struct {
	mu       sync.RWMutex
	articles map[string]Article
}

func main() {
	// Parse HTML templates
	parsedTemplates := template.Must(template.New("").Parse(`
		{{define "index.html"}}
			<h1>Articles</h1>
			<a href="/articles/new">Create New Article</a>
			<ul>
			{{range .}}
				<li><a href="/articles/{{.ID}}">{{.Title}}</a> - <a href="/articles/{{.ID}}/edit">Edit</a></li>
			{{end}}
			</ul>
		{{end}}

		{{define "show.html"}}
			<h1>{{.Title}}</h1>
			<p>{{.Content}}</p>
			<a href="/articles">Back to list</a>
		{{end}}

		{{define "form.html"}}
			<h1>Article Form</h1>
			<form method="POST">
				<label>Title: <input type="text" name="title" value="{{.Title}}"/></label><br/>
				<label>Content: <textarea name="content">{{.Content}}</textarea></label><br/>
				<button type="submit">Save</button>
			</form>
		{{end}}
	`))

	store := &ArticleStore{
		articles: map[string]Article{
			"art-1": {ID: "art-1", Title: "First Post", Content: "Hello World!"},
		},
	}

	configuration := router.DefaultConfig()
	configuration.Renderer = HTMLTemplateRenderer{templates: parsedTemplates}
	application := router.New(configuration)

	// Routes
	application.MVC(http.MethodGet, "/articles", store.ListArticles)
	application.MVC(http.MethodGet, "/articles/new", store.NewArticleForm)
	application.MVC(http.MethodPost, "/articles/new", store.CreateArticle)
	application.MVC(http.MethodGet, "/articles/{id}", store.GetArticle)
	application.MVC(http.MethodGet, "/articles/{id}/edit", store.EditArticleForm)
	application.MVC(http.MethodPost, "/articles/{id}/edit", store.UpdateArticle)
	application.MVC(http.MethodPost, "/articles/{id}/delete", store.DeleteArticle)

	log.Println("MVC Server running at http://localhost:8080/articles")
	log.Fatal(application.Run(":8080"))
}

func (store *ArticleStore) ListArticles(context *router.Context) error {
	store.mu.RLock()
	defer store.mu.RUnlock()

	var list []Article
	for _, article := range store.articles {
		list = append(list, article)
	}
	return context.View(http.StatusOK, "index.html", list)
}

func (store *ArticleStore) NewArticleForm(context *router.Context) error {
	return context.View(http.StatusOK, "form.html", Article{})
}

func (store *ArticleStore) CreateArticle(context *router.Context) error {
	var form ArticleForm
	if bindError := context.Bind(&form); bindError != nil {
		return bindError
	}

	store.mu.Lock()
	newID := "art-2"
	article := Article{ID: newID, Title: form.Title, Content: form.Content}
	store.articles[newID] = article
	store.mu.Unlock()

	return context.Redirect(http.StatusSeeOther, "/articles/"+newID)
}

func (store *ArticleStore) GetArticle(context *router.Context) error {
	articleID := context.PathParameter("id")
	store.mu.RLock()
	article, articleExists := store.articles[articleID]
	store.mu.RUnlock()

	if !articleExists {
		return router.NewHTTPError(http.StatusNotFound, "Article not found", nil)
	}
	return context.View(http.StatusOK, "show.html", article)
}

func (store *ArticleStore) EditArticleForm(context *router.Context) error {
	articleID := context.PathParameter("id")
	store.mu.RLock()
	article, articleExists := store.articles[articleID]
	store.mu.RUnlock()

	if !articleExists {
		return router.NewHTTPError(http.StatusNotFound, "Article not found", nil)
	}
	return context.View(http.StatusOK, "form.html", article)
}

func (store *ArticleStore) UpdateArticle(context *router.Context) error {
	articleID := context.PathParameter("id")
	var form ArticleForm
	if bindError := context.Bind(&form); bindError != nil {
		return bindError
	}

	store.mu.Lock()
	article, articleExists := store.articles[articleID]
	if !articleExists {
		store.mu.Unlock()
		return router.NewHTTPError(http.StatusNotFound, "Article not found", nil)
	}

	article.Title = form.Title
	article.Content = form.Content
	store.articles[articleID] = article
	store.mu.Unlock()

	return context.Redirect(http.StatusSeeOther, "/articles/"+articleID)
}

func (store *ArticleStore) DeleteArticle(context *router.Context) error {
	articleID := context.PathParameter("id")
	store.mu.Lock()
	delete(store.articles, articleID)
	store.mu.Unlock()

	return context.Redirect(http.StatusSeeOther, "/articles")
}
```

---

## 5. Step 3: Templ Component Project (`templ` CRUD)

[Templ](https://github.com/a-h/templ) is a modern type-safe component engine for Go. You can easily integrate Templ components into MasterRouter using `router.HandleHTTP` or a `templ.Component` wrapper.

### Integration Approach

Templ provides `templ.HandlerComponent(component)` which returns a standard `http.Handler`. MasterRouter's `HandleHTTP` or custom context methods make rendering Templ components straightforward.

### Helper Extension for Context

```go
func RenderTempl(context *router.Context, statusCode int, component templ.Component) error {
	context.Writer.WriteHeader(statusCode)
	return component.Render(context.Request.Context(), context.Writer)
}
```

### Full Templ CRUD Example

```go
package main

import (
	"context"
	"io"
	"log"
	"net/http"

	"github.com/a-h/templ"
	"github.com/lemadane/master-router/router"
)

// Example Inline Templ Component (in actual projects, generated via templ generate)
func UserPage(name string) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "<div><h1>User Profile: "+name+"</h1></div>")
		return err
	})
}

func main() {
	configuration := router.DefaultConfig()
	application := router.New(configuration)

	// Use HandleHTTP with templ.Handler
	application.HandleHTTP(http.MethodGet, "/templ/user", templ.Handler(UserPage("Lemuel")))

	// Or use custom handler func
	application.Auto(http.MethodGet, "/templ/custom", func(routerContext *router.Context) error {
		routerContext.Writer.WriteHeader(http.StatusOK)
		return UserPage("Adane").Render(routerContext.Request.Context(), routerContext.Writer)
	})

	log.Println("Templ server listening on http://localhost:8080/templ/user")
	log.Fatal(application.Run(":8080"))
}
```

---

## 6. Step 4: HTMX Dynamic Frontend Project (HTMX CRUD)

MasterRouter includes dedicated helpers for building interactive HTMX applications:
- `context.IsHTMX()`: Detects `HX-Request` header and automatically appends `Vary: HX-Request`.
- `context.HXTrigger(eventName)`: Triggers client-side events.
- `context.HXTriggerJSON(eventData)`: Sends event data as JSON.
- `context.HXPushURL(targetURL)` / `context.HXReplaceURL(targetURL)`: Updates browser history.
- `context.HXReswap(swapOption)`: Sets swap behavior.

### Full HTMX CRUD Example

```go
package main

import (
	"html/template"
	"io"
	"log"
	"net/http"
	"sync"

	"github.com/lemadane/master-router/router"
)

type TodoItem struct {
	ID        string `json:"id"`
	Task      string `json:"task" form:"task" validate:"required"`
	Completed bool   `json:"completed"`
}

type TodoStore struct {
	mu    sync.RWMutex
	todos map[string]TodoItem
}

type HTMXRenderer struct {
	templates *template.Template
}

func (renderer HTMXRenderer) Render(writer io.Writer, templateName string, data any) error {
	return renderer.templates.ExecuteTemplate(writer, templateName, data)
}

func main() {
	parsedTemplates := template.Must(template.New("").Parse(`
		{{define "page.html"}}
			<!DOCTYPE html>
			<html>
			<head>
				<script src="https://unpkg.com/htmx.org@1.9.10"></script>
			</head>
			<body>
				<h1>HTMX Todo App</h1>
				<form hx-post="/todos" hx-target="#todo-list" hx-swap="beforeend">
					<input type="text" name="task" placeholder="New Task..." required />
					<button type="submit">Add Task</button>
				</form>
				<ul id="todo-list">
					{{range .}}
						{{template "todo-item.html" .}}
					{{end}}
				</ul>
			</body>
			</html>
		{{end}}

		{{define "todo-item.html"}}
			<li id="todo-{{.ID}}">
				<span>{{.Task}}</span>
				<button hx-delete="/todos/{{.ID}}" hx-target="#todo-{{.ID}}" hx-swap="outerHTML">Delete</button>
			</li>
		{{end}}
	`))

	store := &TodoStore{
		todos: map[string]TodoItem{
			"td-1": {ID: "td-1", Task: "Learn MasterRouter", Completed: false},
		},
	}

	configuration := router.DefaultConfig()
	configuration.Renderer = HTMXRenderer{templates: parsedTemplates}
	application := router.New(configuration)

	application.MVC(http.MethodGet, "/todos", store.GetTodos)
	application.MVC(http.MethodPost, "/todos", store.CreateTodo)
	application.MVC(http.MethodDelete, "/todos/{id}", store.DeleteTodo)

	log.Println("HTMX Todo App running at http://localhost:8080/todos")
	log.Fatal(application.Run(":8080"))
}

func (store *TodoStore) GetTodos(context *router.Context) error {
	store.mu.RLock()
	defer store.mu.RUnlock()

	var list []TodoItem
	for _, todo := range store.todos {
		list = append(list, todo)
	}

	// Full page render vs fragment swap
	if context.IsHTMX() {
		return context.View(http.StatusOK, "todo-item.html", list)
	}
	return context.View(http.StatusOK, "page.html", list)
}

func (store *TodoStore) CreateTodo(context *router.Context) error {
	var input TodoItem
	if bindError := context.Bind(&input); bindError != nil {
		return bindError
	}

	store.mu.Lock()
	newID := "td-2"
	todo := TodoItem{ID: newID, Task: input.Task, Completed: false}
	store.todos[newID] = todo
	store.mu.Unlock()

	// Trigger client-side HTMX notification
	context.HXTrigger("todoCreated")

	// Return HTML fragment for HTMX to append
	return context.View(http.StatusCreated, "todo-item.html", todo)
}

func (store *TodoStore) DeleteTodo(context *router.Context) error {
	todoID := context.PathParameter("id")

	store.mu.Lock()
	delete(store.todos, todoID)
	store.mu.Unlock()

	// Return empty string to delete target element from DOM
	return context.HTML(http.StatusOK, "")
}
```

---

## 7. Step 5: PTEGo Template Engine Project (PTEGo CRUD)

PTEGo can implement `router.Renderer` directly or through a small adapter.

### PTEGo Adapter

```go
type PTEGoEngine interface {
	RenderString(templateName string, data any) (string, error)
}

type PTEGoAdapter struct {
	Engine PTEGoEngine
}

func (adapter PTEGoAdapter) Render(writer io.Writer, templateName string, data any) error {
	outputString, renderError := adapter.Engine.RenderString(templateName, data)
	if renderError != nil {
		return renderError
	}
	_, writeError := io.WriteString(writer, outputString)
	return writeError
}
```

### Full PTEGo CRUD Example

```go
package main

import (
	"fmt"
	"io"
	"log"
	"net/http"

	"github.com/lemadane/master-router/router"
)

// Mock PTEGo engine implementation for demonstration
type MockPTEGoEngine struct{}

func (engine MockPTEGoEngine) RenderString(templateName string, data any) (string, error) {
	return fmt.Sprintf("<html><body><h1>PTEGo View: %s</h1><pre>%+v</pre></body></html>", templateName, data), nil
}

func main() {
	configuration := router.DefaultConfig()
	configuration.Renderer = PTEGoAdapter{Engine: MockPTEGoEngine{}}

	application := router.New(configuration)

	application.MVC(http.MethodGet, "/dashboard", func(context *router.Context) error {
		dashboardData := map[string]string{"user": "Lemuel", "role": "Administrator"}
		return context.Respond(http.StatusOK, "dashboard.pte", dashboardData)
	})

	log.Println("PTEGo Application running at http://localhost:8080/dashboard")
	log.Fatal(application.Run(":8080"))
}
```

---

## 8. Middleware & Graceful Shutdown

### Custom Middleware

```go
func LoggingMiddleware() router.Middleware {
	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			log.Printf("Start %s %s", request.Method, request.URL.Path)
			nextHandler.ServeHTTP(writer, request)
			log.Printf("Completed %s %s", request.Method, request.URL.Path)
		})
	}
}
```

### Server Configuration & Graceful Shutdown

```go
configuration := router.DefaultConfig()
configuration.ReadTimeout = 10 * time.Second
configuration.WriteTimeout = 20 * time.Second
configuration.ShutdownTimeout = 5 * time.Second

application := router.New(configuration)

// Run() handles SIGINT and SIGTERM gracefully:
if runError := application.Run(":8080"); runError != nil {
	log.Fatal(runError)
}
```

---

## Conclusion

MasterRouter provides a unified, production-ready Go routing framework supporting REST APIs, traditional HTML rendering, Templ components, HTMX dynamic apps, and PTEGo templates with built-in validation, security headers, and graceful shutdown.
