package staffui

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	authapi "github.com/SORNISITH/auth-api"
	dbconnector "github.com/SORNISITH/db-connector"
	"github.com/gin-gonic/gin"
)

type fakeAuth struct{ authapi.Authenticator }

func (fakeAuth) CurrentUser(c *gin.Context) (authapi.User, bool) {
	id := c.GetHeader("User")
	return authapi.User{ID: id, Username: id + "<b>"}, id != ""
}

func open(t *testing.T, config Config) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ any) { c.AbortWithStatus(500) }))
	works := map[string][]string{"sales": {"orders"}, "root": {"orders", "reports", StaffArea}}
	config.Router, config.Auth = r, fakeAuth{}
	config.May = func(id string, areas ...string) bool {
		return slices.ContainsFunc(areas, func(area string) bool { return slices.Contains(works[id], area) })
	}
	if err := New(config).Init(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestStaffOnly(t *testing.T) {
	r := open(t, Config{
		LogoutURL: "/api/logout", Scale: 1.4, Width: 420, PageCSS: ".top{display:none}",
		Pages: []Page{{Name: "Orders", URL: "/admin/shop#/admin", Areas: []string{"orders"}}, {Name: "Sales", URL: "/admin/shop#/admin/sales", Areas: []string{"reports"}}, {Name: "Visitors", URL: "/visits", Areas: []string{"reports"}}},
		Areas: []Area{{"orders", "Orders work"}, {"reports", "Reports work"}}, Customers: []string{"seller"},
		Roles: func(context.Context, string) ([]string, error) { return []string{"night_shift", "seller"}, nil },
		Overview: func(_ context.Context, may func(...string) bool) ([]Summary, error) {
			return []Summary{{"Orders", "/admin/shop", []string{"orders"}, []Number{{"Waiting", "5", true}, {"Sent", "6", false}}}, {"Visits", "/visits", []string{"reports"}, []Number{{"Today", "77", false}}}}, nil
		},
	})
	page := func(c *gin.Context) {
		c.Header("ETag", "x")
		c.Data(201, "text/html; charset=utf-8", []byte("<html><body class=x>hello</body></html>"))
	}
	r.GET("/admin/shop", page)
	r.GET("/visits", func(c *gin.Context) {
		if c.Query("break") != "" {
			_, _ = c.Writer.WriteString("half")
			panic("x")
		}
		page(c)
	})
	r.GET("/shop", page)
	for _, test := range []struct {
		user, path string
		code       int
		want, not  string
	}{
		{"", "/admin", 303, "", "Dashboard"},
		{"", "/visits", 303, "", "hello"},
		{"ann", "/admin", 403, "Only for the staff", `id="nz-staff"`},
		{"ann", "/visits", 403, "Only for the staff", "hello"},
		{"ann", "/shop", 201, "<body class=x>hello", `id="nz-staff"`},
		{"sales", "/visits", 403, "", "hello"},
		{"sales", "/admin/staff", 403, "", "settings"},
		{"sales", "/admin", 200, "<b>5</b>", "<td>77</td>"},
		{"sales", "/admin", 200, "<td>Night shift</td>", "Reports work"},
		{"sales", "/admin", 200, "<td>6</td>", "<b>6</b>"},
		{"sales", "/admin/shop", 201, `href="/admin/shop#/admin"`, "/admin/sales"},
		{"root", "/admin/shop", 201, "/admin/sales", "root<b>"},
		{"root", "/visits", 201, `<body class=x><style>`, "never"},
		{"root", "/visits?break=1", 500, "", "half"},
		{"root", "/admin", 200, "<td>77</td>", "never"},
		{"root", "/admin/staff", 200, `id="people"`, "never"},
	} {
		w, q := httptest.NewRecorder(), httptest.NewRequest("GET", test.path, nil)
		q.Header.Set("User", test.user)
		r.ServeHTTP(w, q)
		if body := w.Body.String(); w.Code != test.code || !strings.Contains(body, test.want) || strings.Contains(body, test.not) {
			t.Errorf("%+v: %d %s", test, w.Code, body)
		}
		if test.user == "root" && w.Header().Get("ETag") != "" {
			t.Error("the page with the menu has the ETag of the page without")
		}
	}
}

func TestTexts(t *testing.T) {
	source, _ := web.ReadFile("web/km.json")
	var texts map[string]string
	if err := json.Unmarshal(source, &texts); err != nil {
		t.Fatal(err)
	}
	for file, find := range map[string]string{"web/page.html": `\{\{t "([^"]+)"`, "web/bar.html": `\{\{t "([^"]+)"`, "web/view.html": `\{\{t "([^"]+)"`, "web/staff.js": `\bt\('([^']+)'`} {
		page, _ := web.ReadFile(file)
		found := regexp.MustCompile(find).FindAllSubmatch(page, -1)
		if len(found) == 0 {
			t.Error("no texts in ", file)
		}
		for _, text := range found {
			if texts[string(text[1])] == "" {
				t.Errorf("%s: no Khmer for %q", file, text[1])
			}
		}
	}
	r := open(t, Config{Lang: "km"})
	w, q := httptest.NewRecorder(), httptest.NewRequest("GET", "/admin/staff", nil)
	q.Header.Set("User", "root")
	if r.ServeHTTP(w, q); !strings.Contains(w.Body.String(), "បុគ្គលិក") {
		t.Error("not in Khmer")
	}
	for _, wrong := range []Config{{}, {Lang: "xx"}, {Theme: "pink"}, {Pages: []Page{{Name: "x", URL: "/x"}}}, {Pages: []Page{{Name: "x", URL: "x", Areas: []string{"a"}}}}} {
		if wrong.Lang+wrong.Theme != "" || wrong.Pages != nil {
			wrong.Router, wrong.Auth, wrong.May = gin.New(), fakeAuth{}, func(string, ...string) bool { return true }
		}
		if New(wrong).Init() == nil {
			t.Errorf("accepted: %+v", wrong)
		}
	}
}

func TestView(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testView(t, nil, "") })
	for dialect, dsn := range map[string]string{
		"sqlite":   filepath.Join(t.TempDir(), "x.db"),
		"postgres": cmp.Or(os.Getenv("DB_TEST_POSTGRES_DSN"), "postgres://nzshare:nzshare@127.0.0.1:5432/nzshare?sslmode=disable"),
		"mysql":    cmp.Or(os.Getenv("DB_TEST_MYSQL_DSN"), "nzshare:nzshare@tcp(127.0.0.1:3306)/nzshare?parseTime=true"),
	} {
		t.Run(dialect, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			db, err := dbconnector.Open(ctx, dbconnector.Config{Dialect: dbconnector.Dialect(dialect), DSN: dsn})
			if err != nil {
				if dialect == "sqlite" {
					t.Fatal(err)
				}
				t.Skip("no server: ", err)
			}
			defer db.Close()
			defer db.DB.Exec("DROP TABLE nz_staff_views_test")
			testView(t, db.DB, dialect)
		})
	}
}

// server: one of the servers of an app.
func server(t *testing.T, db *sql.DB, dialect string) *gin.Engine {
	var m *Module
	r := gin.New()
	m = New(Config{DB: db, Dialect: dialect, Table: "nz_staff_views_test", Router: r, Auth: fakeAuth{}, Pages: []Page{{Name: "Orders", URL: "/orders", Areas: []string{"orders"}}},
		Views: func(_ context.Context, id string) ([]string, error) {
			if id != "root" {
				return nil, nil
			}
			return []string{"sales"}, nil
		},
		May: func(id string, areas ...string) bool {
			if role := m.View(id); role != "" {
				id = role
			}
			return id == "root" || id == "sales" && slices.Contains(areas, "orders")
		}})
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	page := func(c *gin.Context) { c.Data(200, "text/html", []byte("<body>"+c.GetHeader("If-None-Match"))) }
	r.GET("/orders", page)
	r.GET("/", page)
	r.POST("/api/perm/roles", func(c *gin.Context) { c.Status(204) })
	return r
}

func testView(t *testing.T, db *sql.DB, dialect string) {
	servers, turn := []*gin.Engine{server(t, db, dialect)}, 0
	if db != nil { // every request goes to the other server
		servers = append(servers, server(t, db, dialect))
	}
	call := func(user, method, path, role string) (int, string, string) {
		w, q := httptest.NewRecorder(), httptest.NewRequest(method, path, strings.NewReader("role="+role))
		q.Header.Set("User", user)
		q.Header.Set("Accept", "text/html")
		q.Header.Set("If-None-Match", "saved-copy")
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if role == "evil" {
			q.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		turn++
		servers[turn%len(servers)].ServeHTTP(w, q)
		return w.Code, w.Header().Get("Location"), w.Body.String()
	}
	for _, step := range []struct {
		user, method, path, role string
		code                     int
		want, not                string
	}{
		{"root", "GET", "/", "", 200, "saved-copy", `id="nz-view"`},
		{"root", "GET", "/admin", "", 200, `value="customer"`, `id="nz-view"`},
		{"sales", "GET", "/admin", "", 200, `id="nz-staff"`, `value="customer"`},
		{"sales", "POST", "/admin/view", "sales", 403, "", "x"},
		{"", "POST", "/admin/view", "customer", 403, "", "x"},
		{"root", "POST", "/admin/view", "boss", 403, "", "x"},
		{"root", "POST", "/admin/view", "evil", 403, "", "x"},
		{"root", "POST", "/admin/view", "sales", 303, "/admin", "x"},
		{"root", "GET", "/orders", "", 200, `id="nz-view"`, "/admin/staff"},
		{"root", "GET", "/admin/staff", "", 403, `id="nz-view"`, `id="nz-staff"`},
		{"root", "POST", "/api/perm/roles", "", 403, "your own role", "x-x"},
		{"sales", "POST", "/api/perm/roles", "", 204, "", "x"},
		{"root", "POST", "/admin/view", "customer", 303, "/", "/admin"},
		{"root", "GET", "/orders", "", 403, `id="nz-view"`, `id="nz-staff"`},
		{"root", "GET", "/", "", 200, `id="nz-view"`, "saved-copy"},
		{"sales", "GET", "/", "", 200, "saved-copy", `id="nz-view"`},
		{"root", "POST", "/admin/view", "", 303, "/admin", "x"},
		{"root", "GET", "/admin/staff", "", 200, `id="nz-staff"`, `id="nz-view"`},
	} {
		if code, to, body := call(step.user, step.method, step.path, step.role); code != step.code || !strings.Contains(to+body, step.want) || strings.Contains(to+body, step.not) {
			t.Errorf("%+v: %d %s %s", step, code, to, body)
		}
	}
}

func TestLanguages(t *testing.T) {
	texts := map[string]map[string]string{}
	for _, lang := range []string{"km", "vi", "zh"} {
		source, err := web.ReadFile("web/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]string
		if err := json.Unmarshal(source, &all); err != nil {
			t.Fatal(err)
		}
		texts[lang] = all
	}
	for key := range texts["km"] {
		if texts["vi"][key] == "" || texts["zh"][key] == "" {
			t.Errorf("%q is not in every language", key)
		}
	}
}
