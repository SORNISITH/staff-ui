// Demo of staff-ui: go run ./example, then open http://127.0.0.1:8093
package main

import (
	"context"
	_ "embed"
	"html/template"
	"log"
	"net/http"

	authapi "github.com/SORNISITH/auth-api"
	staffui "github.com/SORNISITH/staff-ui"
	themeui "github.com/SORNISITH/theme-ui"
	"github.com/gin-gonic/gin"
)

//go:embed index.html
var pageText string

var page = template.Must(template.New("page").Parse(pageText))

// demoAuth [Private]: everyone is the user "demo", never use it in a real app.
type demoAuth struct{}

func (demoAuth) CurrentUser(*gin.Context) (authapi.User, bool) {
	return authapi.User{ID: "demo", Email: "demo@example.com", Username: "demo"}, true
}
func (demoAuth) InjectUser() gin.HandlerFunc  { return func(*gin.Context) {} }
func (demoAuth) RequireAuth() gin.HandlerFunc { return func(*gin.Context) {} }

// check [Private]: stops the demo on a setup error.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	r := gin.New()
	check(themeui.New(themeui.Config{Router: r, Pick: func(c *gin.Context) themeui.Theme {
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		return theme
	}}).Init())
	r.GET("/", func(c *gin.Context) {
		if name, set := c.GetQuery("theme"); set {
			if theme, ok := themeui.Find(name); ok {
				c.SetCookie("theme", theme.Name, 0, "/", "", false, true)
			} else {
				c.SetCookie("theme", "", -1, "/", "", false, true)
			}
			c.Redirect(http.StatusSeeOther, "/")
			return
		}
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		c.Header("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(c.Writer, gin.H{"Themes": themeui.Themes, "Theme": theme}); err != nil {
			log.Print(err)
		}
	})

	staff := staffui.New(staffui.Config{
		Router: r, Auth: demoAuth{}, Prefix: "/admin", Title: "Sok Staff", HomeURL: "/",
		May: func(string, ...string) bool { return true },
		Pages: []staffui.Page{
			{Name: "Orders", URL: "/admin/orders", Group: "Shop", Areas: []string{"orders"}},
			{Name: "Products", URL: "/admin/products", Group: "Shop", Areas: []string{"products"}},
		},
		Areas: []staffui.Area{
			{Name: "orders", Text: "Orders"},
			{Name: "products", Text: "Products"},
		},
		Overview: func(context.Context, func(...string) bool) ([]staffui.Summary, error) {
			return []staffui.Summary{
				{Name: "Orders", URL: "/admin/orders", Areas: []string{"orders"}, Numbers: []staffui.Number{
					{Name: "Waiting", Value: "3", Wait: true},
					{Name: "Today", Value: "14"},
				}},
			}, nil
		},
		Roles: func(context.Context, string) ([]string, error) { return []string{"manager"}, nil },
		Views: func(context.Context, string) ([]string, error) { return []string{"cashier", "packer"}, nil },
	})
	check(staff.Init())

	r.GET("/admin/orders", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(`<!doctype html><html><head><meta charset="utf-8"><title>Orders</title><style>body{margin:0;padding:1.5rem;font:16px/1.5 var(--nz-font,system-ui,sans-serif);background:var(--nz-bg,#f2f2f2);color:var(--nz-text,#222)}</style></head><body><h1>Orders</h1><p>3 waiting orders in the simulated shop.</p></body></html>`))
	})
	r.GET("/admin/products", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(`<!doctype html><html><head><meta charset="utf-8"><title>Products</title><style>body{margin:0;padding:1.5rem;font:16px/1.5 var(--nz-font,system-ui,sans-serif);background:var(--nz-bg,#f2f2f2);color:var(--nz-text,#222)}</style></head><body><h1>Products</h1><p>12 products in stock.</p></body></html>`))
	})
	r.GET("/api/perm/me", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"user": gin.H{"id": "demo", "email": "demo@example.com"}, "root": true, "manage": true})
	})
	r.GET("/api/perm/users", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"users": []gin.H{{"id": "demo", "email": "demo@example.com", "username": "demo", "roles": []string{"manager"}}}})
	})
	r.GET("/api/perm/roles", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"roles": []gin.H{{"name": "manager", "description": "Shop manager", "permissions": []gin.H{{"object": "orders", "action": "manage"}}}}})
	})

	check(r.Run("127.0.0.1:8093"))
}
