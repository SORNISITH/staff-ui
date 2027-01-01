// Package staffui:
//
//	s := staffui.New(staffui.Config{Router: r, Auth: auth, May: may, Pages: pages, Areas: areas})
//	err := s.Init() // before the modules with staff pages
//
// Routes: GET /admin  GET /admin/staff  POST /admin/view
// Custom: Config{Prefix: "/staff", Lang: "km", CSS: ":root{--nz-staff:#1f5fa8}"}
package staffui

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	authapi "github.com/SORNISITH/auth-api"
	dbtable "github.com/SORNISITH/db-table"
	"github.com/gin-gonic/gin"
)

//go:embed web
var web embed.FS

//go:embed web/staff.css
var sheet string

//go:embed web/bar.css
var barSheet string

// StaffArea [Public]: the work area of the staff list, May must be true only for people who manage the staff.
const StaffArea = "staff"

// Page [Public]: a page in the menu; only the staff of one of its areas can open it.
type Page struct {
	Name  string
	URL   string   // "/admin/orders", or "/admin/shop#/admin/sales"
	Group string   // "Shop", title in the menu
	Areas []string // {"orders"}
}

// Area [Public]: a kind of work that a role can have, saved as the permission "manage" on Name.
type Area struct {
	Name string // "orders"
	Text string // "Orders"
}

// Summary [Public]: the state of one kind of work, a box on the first page.
type Summary struct {
	Name    string // "Shops"
	URL     string // "/sell/admin"
	Areas   []string
	Numbers []Number
}

// Number [Public]: one line of a Summary.
type Number struct {
	Name  string // "Waiting"
	Value string // "5"
	Wait  bool   // true -> somebody has to do it, also shown on top
}

// Config [Public]: settings and dependencies.
type Config struct {
	Router    gin.IRouter
	Auth      authapi.Authenticator
	May       func(userID string, areas ...string) bool // true when the person works in one of the areas
	Prefix    string                                    // "/admin" (default)
	Title     string                                    // "Staff" (default)
	HomeURL   string                                    // "/" (default), the page for customers
	LoginURL  string                                    // "/login" (default)
	LogoutURL string                                    // "/api/logout", "" -> no button
	API       string                                    // "/api/perm" (default), routes of auth-perm
	Pages     []Page                                    // the menu
	Icons     map[string]string                         // {"Shop": "M4 4h16v16H4z"}: icon of a group, the path of a 24x24 SVG
	Areas     []Area                                    // what a role can do
	Customers []string                                  // {"seller"}: roles that are not staff
	// Overview: the boxes of the first page; may tells if the person works in an area, so you read only what is needed
	Overview func(ctx context.Context, may func(areas ...string) bool) ([]Summary, error)
	// Roles: names of the roles of a person, {"store_manager"}
	Roles func(ctx context.Context, userID string) ([]string, error)
	// Views: roles that this person may look as, {"cashier", "seller"}, none -> no switch; use View in May
	Views func(ctx context.Context, userID string) ([]string, error)
	// DB: saves who looks as which role, for more servers and after a restart; nil -> memory of one server
	DB      *sql.DB
	Dialect string  // "sqlite" (default) | "postgres" | "mysql"
	Table   string  // "nz_staff_views" (default)
	Scale   float64 // 1 (default), 1.4: all staff pages and the menu are bigger on a computer
	Width   int     // 280 (default), pixels of the menu on a computer, one third of the window at most
	Lang    string  // "en" (default) | "km" | "vi" | "zh"
	// Languages: {{"en", "English"}, {"km", "ខ្មែរ"}} -> a list in the menu, needs LangOf and LangAPI
	Languages []Language
	LangOf    func(c *gin.Context) string // lang.Lang of lang-api
	LangAPI   string                      // "/api/lang", gets {"lang": "km"}
	// LangTexts: {"km": {"Orders": "ការកុម្ម៉ង់"}}, like Texts for one language
	LangTexts map[string]map[string]string
	Theme     string            // "auto" (default) | "light" | "dark"
	Texts     map[string]string // {"Dashboard": "Start"}
	CSS       string            // added to the pages and the menu
	PageCSS   string            // ".top{display:none}", added to the pages of Config.Pages
}

// Language [Public]: one language to choose.
type Language struct {
	Code string // "km"
	Name string // "ខ្មែរ"
	Flag string // "/flags/km.svg", a small picture 3:2; "" -> none
}

// tongue [Private]: the texts and templates of one language.
type tongue struct {
	code  string
	texts map[string]string
	pages *template.Template
}

// Module [Public]: the staff pages.
type Module struct {
	config Config
	base   string
	langs  map[string]*tongue
	areas  map[string][]string // path of a page -> its areas
	views  sync.Map            // without DB: user ID -> role
	saved  dbtable.Table[look]
}

// look [Private]: a person who looks as another role now.
type look struct {
	User string `db:"user_id,key,size=191"`
	Role string `db:"role,size=191"`
}

// New [Public]: creates the module.
func New(config Config) *Module {
	for value, fallback := range map[*string]string{&config.Dialect: "sqlite", &config.Table: "nz_staff_views", &config.Prefix: "/admin", &config.Title: "Staff", &config.HomeURL: "/", &config.LoginURL: "/login", &config.API: "/api/perm", &config.Lang: "en", &config.Theme: "auto"} {
		if *value == "" {
			*value = fallback
		}
	}
	if config.Scale == 0 {
		config.Scale = 1
	}
	if config.Width == 0 {
		config.Width = 280
	}
	return &Module{config: config, langs: map[string]*tongue{}, areas: map[string][]string{}, saved: dbtable.Table[look]{DB: config.DB, Dialect: config.Dialect, Name: config.Table}}
}

// Init [Public]: mounts the pages and puts the menu on the staff pages that are mounted later.
func (m *Module) Init() error {
	c := &m.config
	if c.Router == nil || c.Auth == nil || c.May == nil {
		return errors.New("staff-ui: Router, Auth and May are required")
	}
	if c.Theme != "auto" && c.Theme != "light" && c.Theme != "dark" {
		return fmt.Errorf("staff-ui: unknown Theme %q", c.Theme)
	}
	if !(c.Scale >= 0.5 && c.Scale <= 3) || c.Width < 200 || c.Width > 800 {
		return errors.New("staff-ui: Scale must be 0.5 to 3, Width 200 to 800")
	}
	if len(c.Languages) > 0 && (c.LangOf == nil || c.LangAPI == "") {
		return errors.New("staff-ui: Languages needs LangOf and LangAPI")
	}
	for _, l := range append([]Language{{Code: c.Lang}}, c.Languages...) {
		if err := m.learn(l.Code); err != nil {
			return err
		}
	}
	if c.DB != nil && c.Views != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := m.saved.Sync(ctx); err != nil {
			return fmt.Errorf("staff-ui: %w", err)
		}
	}
	if group, ok := c.Router.(interface{ BasePath() string }); ok {
		m.base = strings.TrimRight(group.BasePath(), "/")
	}
	m.base += c.Prefix
	c.Pages = append(append([]Page{{Name: "Dashboard", URL: m.base}}, c.Pages...), Page{Name: "Staff and roles", URL: m.base + "/staff", Group: "People", Areas: []string{StaffArea}})
	for _, page := range c.Pages[1:] {
		address, err := url.Parse(page.URL)
		if err != nil || !strings.HasPrefix(address.Path, "/") || len(page.Areas) == 0 {
			return fmt.Errorf("staff-ui: page %q needs a URL with / and Areas", page.Name)
		}
		m.areas[address.Path] = append(m.areas[address.Path], page.Areas...)
		m.areas[m.base] = append(m.areas[m.base], page.Areas...)
	}
	c.Router.Use(m.handle)
	c.Router.GET(c.Prefix, m.dashboard)
	c.Router.GET(c.Prefix+"/staff", m.page)
	c.Router.POST(c.Prefix+"/view", m.handleView)
	for _, name := range []string{"staff.js", "bar.js"} {
		script, err := web.ReadFile("web/" + name)
		if err != nil {
			return fmt.Errorf("staff-ui: %w", err)
		}
		c.Router.GET(c.Prefix+"/web/"+name, func(g *gin.Context) {
			g.Header("Cache-Control", "no-cache")
			g.Header("X-Content-Type-Options", "nosniff")
			g.Data(http.StatusOK, "text/javascript; charset=utf-8", script)
		})
	}
	return nil
}

// Staff [Public]: reports if a person can open one of the staff pages.
func (m *Module) Staff(userID string) bool { return m.config.May(userID, m.areas[m.base]...) }

// learn [Private]: reads the texts and templates of a language.
func (m *Module) learn(code string) error {
	l := &tongue{code: code, texts: map[string]string{}}
	if code != "en" {
		source, err := web.ReadFile("web/" + code + ".json")
		if err != nil {
			return fmt.Errorf("staff-ui: unknown Lang %q", code)
		}
		if err := json.Unmarshal(source, &l.texts); err != nil {
			return fmt.Errorf("staff-ui: %w", err)
		}
	}
	maps.Copy(l.texts, m.config.Texts)
	maps.Copy(l.texts, m.config.LangTexts[code])
	var err error
	if l.pages, err = template.New("").Funcs(template.FuncMap{"t": l.text, "icon": m.icon, "nice": l.nice}).ParseFS(web, "web/*.html"); err != nil {
		return fmt.Errorf("staff-ui: %w", err)
	}
	m.langs[code] = l
	return nil
}

// lang [Private]: the language of a visitor.
func (m *Module) lang(c *gin.Context) *tongue {
	if m.config.LangOf != nil {
		if l := m.langs[m.config.LangOf(c)]; l != nil {
			return l
		}
	}
	return m.langs[m.config.Lang]
}

// text [Private]: translates a text.
func (l *tongue) text(text string) string {
	if own := l.texts[text]; own != "" {
		return own
	}
	return text
}

// icon [Private]: the icon of a group.
func (m *Module) icon(group string) string {
	if own := m.config.Icons[group]; own != "" {
		return own
	}
	return "M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z"
}

// Customer [Public]: the role in View of somebody without any role.
const Customer = "customer"

// View [Public]: returns the role this person looks as now, "" for the own rights.
func (m *Module) View(userID string) string {
	if m.config.DB != nil {
		if userID == "" || m.config.Views == nil {
			return ""
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rows, err := m.saved.Find(ctx, "WHERE user_id = ?", userID)
		if err != nil {
			slog.Error("staff-ui: role of the view", "error", err)
		}
		if len(rows) == 0 {
			return ""
		}
		return rows[0].Role
	}
	role, _ := m.views.Load(userID)
	name, _ := role.(string)
	return name
}

// setView [Private]: saves the role a person looks as, "" for the own rights.
func (m *Module) setView(ctx context.Context, userID, role string) error {
	if m.config.DB == nil {
		if m.views.Delete(userID); role != "" {
			m.views.Store(userID, role)
		}
		return nil
	}
	return dbtable.Tx(ctx, m.config.DB, func(tx *sql.Tx) error {
		if _, err := m.saved.In(tx).Exec(ctx, "DELETE FROM {t} WHERE user_id = ?", userID); err != nil || role == "" {
			return err
		}
		return m.saved.In(tx).Insert(ctx, look{userID, role})
	})
}

// mayView [Private]: returns the roles a person can look as.
func (m *Module) mayView(ctx context.Context, userID string) ([]string, error) {
	if m.config.Views == nil || userID == "" {
		return nil, nil
	}
	roles, err := m.config.Views(ctx, userID)
	if err != nil || len(roles) == 0 {
		return nil, err
	}
	return append([]string{Customer}, slices.DeleteFunc(slices.Clone(roles), func(role string) bool { return role == "" || role == Customer })...), nil
}

// handleView [Route]: POST /admin/view, form field "role", "" = back to the own rights
func (m *Module) handleView(c *gin.Context) {
	if http.NewCrossOriginProtection().Check(c.Request) != nil {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	user, _ := m.config.Auth.CurrentUser(c)
	role := c.PostForm("role")
	if role == "" {
		if err := m.setView(c.Request.Context(), user.ID, ""); err != nil {
			_ = c.Error(err)
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		c.Redirect(http.StatusSeeOther, m.base)
		return
	}
	roles, err := m.mayView(c.Request.Context(), user.ID)
	if err != nil {
		_ = c.Error(err)
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	if !slices.Contains(roles, role) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	if err := m.setView(c.Request.Context(), user.ID, role); err != nil {
		_ = c.Error(err)
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	if m.Staff(user.ID) {
		c.Redirect(http.StatusSeeOther, m.base)
	} else {
		c.Redirect(http.StatusSeeOther, m.config.HomeURL)
	}
}

// handle [Private]: lets only the staff open the staff pages, adds the menu, and the way back for people who look as another role.
func (m *Module) handle(c *gin.Context) {
	path := c.Request.URL.Path
	areas, ours := m.areas[path]
	if !ours && m.config.Views == nil {
		return
	}
	user, ok := m.config.Auth.CurrentUser(c)
	view := m.View(user.ID)
	if !ours {
		if view == "" {
			return
		}
		if c.Request.Method != http.MethodGet && strings.HasPrefix(path, m.config.API+"/") {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": m.lang(c).text("You look as another role. Go back to your own role first.")})
			return
		}
		if c.Request.Method != http.MethodGet || !strings.Contains(c.GetHeader("Accept"), "text/html") {
			return
		}
	}
	c.Header("Cache-Control", "no-store")
	if !ok {
		c.Redirect(http.StatusSeeOther, m.config.LoginURL)
		c.Abort()
		return
	}
	// A saved copy in the browser has the menu of another role.
	c.Request.Header.Del("If-None-Match")
	c.Request.Header.Del("If-Modified-Since")
	w := &writer{ResponseWriter: c.Writer}
	c.Writer = w
	defer func() { c.Writer = w.ResponseWriter }() // also after a panic, so the error page is sent
	open := ours && m.config.May(user.ID, areas...)
	if ours && !open {
		c.Abort()
		m.show(c, http.StatusForbidden, "closed", nil)
	} else {
		c.Next()
	}
	w.send(m.bar(c, user, open, view))
}

// group [Private]: a part of the menu.
type group struct {
	Name  string
	Pages []Page
}

// menu [Private]: the pages of one person.
func (m *Module) menu(userID string) []group {
	var groups []group
	for i, page := range m.config.Pages {
		if i > 0 && !m.config.May(userID, page.Areas...) {
			continue
		}
		at := len(groups) - 1
		for at >= 0 && groups[at].Name != page.Group {
			at--
		}
		if at < 0 {
			groups, at = append(groups, group{Name: page.Group}), len(groups)
		}
		groups[at].Pages = append(groups[at].Pages, page)
	}
	return groups
}

// wide [Private]: the width of the menu on a computer.
func (m *Module) wide() string { return fmt.Sprintf("min(%dpx,34vw)", m.config.Width) }

// bar [Private]: the menu as HTML, and the switch of the role.
func (m *Module) bar(c *gin.Context, user authapi.User, menu bool, view string) []byte {
	name := user.Username
	if name == "" {
		name = user.Email
	}
	views, err := m.mayView(c.Request.Context(), user.ID)
	if err != nil {
		_ = c.Error(err)
	}
	l := m.lang(c)
	data := map[string]any{"Config": m.config, "Lang": l.code, "Base": m.base, "User": name, "Views": views, "View": view, "CSS": template.CSS(strings.ReplaceAll(m.config.CSS, ":root", ":host") + fmt.Sprintf(":host{--size:1;--wide:%s}@media(min-width:62rem){:host{--size:%g}}", m.wide(), m.config.Scale) + barSheet), "Wide": template.CSS(m.wide()), "Percent": template.CSS(fmt.Sprintf("%.4g", m.config.Scale*100)), "PageCSS": template.CSS(m.config.PageCSS)}
	var out bytes.Buffer
	// The templates are tested, they can only fail with a broken Config.
	if menu {
		data["Groups"] = m.menu(user.ID)
		if err := l.pages.ExecuteTemplate(&out, "bar.html", data); err != nil {
			return nil
		}
	}
	if view != "" {
		if err := l.pages.ExecuteTemplate(&out, "view.html", data); err != nil {
			return nil
		}
	}
	return out.Bytes()
}

// nice [Private]: "Store manager" of "store_manager".
func (l *tongue) nice(role string) string {
	if role == "" {
		return ""
	}
	return l.text(strings.ToUpper(role[:1]) + strings.ReplaceAll(role[1:], "_", " "))
}

// page [Route]: GET /admin/staff
func (m *Module) page(c *gin.Context) { m.show(c, http.StatusOK, "staff", nil) }

// dashboard [Route]: GET /admin
func (m *Module) dashboard(c *gin.Context) {
	user, _ := m.config.Auth.CurrentUser(c)
	may := func(areas ...string) bool { return m.config.May(user.ID, areas...) }
	var boxes []Summary
	var roles, work []string
	if m.config.Overview != nil {
		all, err := m.config.Overview(c.Request.Context(), may)
		if err != nil {
			_ = c.Error(err)
		}
		for _, box := range all {
			if may(box.Areas...) {
				boxes = append(boxes, box)
			}
		}
	}
	if m.config.Roles != nil {
		names, err := m.config.Roles(c.Request.Context(), user.ID)
		if err != nil {
			_ = c.Error(err)
		}
		if view := m.View(user.ID); view != "" {
			names = []string{view}
		}
		for _, name := range names {
			if name != "" && !slices.Contains(m.config.Customers, name) {
				roles = append(roles, m.lang(c).nice(name))
			}
		}
	}
	for _, area := range m.config.Areas {
		if may(area.Name) {
			work = append(work, m.lang(c).text(area.Text))
		}
	}
	m.show(c, http.StatusOK, "dashboard", map[string]any{"Boxes": boxes, "Roles": strings.Join(roles, ", "), "Work": strings.Join(work, ", ")})
}

// show [Private]: sends one of the own pages.
func (m *Module) show(c *gin.Context, status int, name string, data map[string]any) {
	var out bytes.Buffer
	user, _ := m.config.Auth.CurrentUser(c)
	l := m.lang(c)
	if err := l.pages.ExecuteTemplate(&out, "page.html", map[string]any{
		"Config": m.config, "Lang": l.code, "Base": m.base, "Mode": name, "Data": data, "CSS": template.CSS(sheet + m.config.CSS),
		"Settings": map[string]any{"api": m.config.API, "login": m.config.LoginURL, "areas": m.config.Areas, "customers": m.config.Customers, "view": m.View(user.ID), "texts": l.texts},
	}); err != nil {
		_ = c.Error(err)
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Data(status, "text/html; charset=utf-8", out.Bytes())
}

var body = regexp.MustCompile(`(?i)<body(\s[^>]*)?>`)

// writer [Private]: keeps the whole page until the menu is in it.
type writer struct {
	gin.ResponseWriter
	held   bytes.Buffer
	status int
}

// WriteHeader [Public]: keeps the status.
func (w *writer) WriteHeader(status int) {
	if status > 0 {
		w.status = status
	}
}

// WriteHeaderNow [Public]: waits for send.
func (w *writer) WriteHeaderNow() {}

// Write [Public]: keeps the data.
func (w *writer) Write(data []byte) (int, error) { return w.held.Write(data) }

// WriteString [Public]: keeps the text.
func (w *writer) WriteString(text string) (int, error) { return w.held.WriteString(text) }

// Status [Public]: returns the kept status.
func (w *writer) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// Size [Public]: returns the size so far.
func (w *writer) Size() int { return w.held.Len() }

// Written [Public]: reports if there is an answer.
func (w *writer) Written() bool { return w.held.Len() > 0 || w.status != 0 }

// Flush [Public]: waits for send.
func (w *writer) Flush() {}

// send [Private]: sends the page, with the menu after <body>.
func (w *writer) send(bar []byte) {
	if !w.Written() {
		return // an error page of another module comes later
	}
	page, head := w.held.Bytes(), w.Header()
	if at := body.FindIndex(page); len(bar) > 0 && at != nil && strings.HasPrefix(head.Get("Content-Type"), "text/html") && head.Get("Content-Encoding") == "" {
		page = bytes.Join([][]byte{page[:at[1]], bar, page[at[1]:]}, nil)
		for _, name := range []string{"Content-Length", "ETag", "Last-Modified"} {
			head.Del(name)
		}
		head.Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(w.Status())
	_, _ = w.ResponseWriter.Write(page)
}
