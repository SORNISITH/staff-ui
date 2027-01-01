# staff-ui: Staff dashboard for Go

**[Example](https://sornisith.github.io/example/staff-ui)**

A separate area for the staff of a Gin app: a menu with a red top, a first page that shows each person the state of their own work, and a page to manage staff and roles. It also puts the menu on the staff pages of your other modules and keeps everybody else out. It works with `auth-api` and `auth-perm`.

## Configuration

```go
staff := staffui.New(staffui.Config{
	Router: r, Auth: auth, LogoutURL: "/api/logout",
	May: func(userID string, areas ...string) bool {
		return slices.ContainsFunc(append(areas, "perm"), func(area string) bool { return perms.Can(userID, area, "manage") })
	},
	Pages: []staffui.Page{
		{Name: "Orders", URL: "/orders/admin", Group: "Shop", Areas: []string{"orders"}},
		{Name: "Reviews", URL: "/comments/admin", Group: "Shop", Areas: []string{"comments"}},
	},
	Areas:     []staffui.Area{{Name: "orders", Text: "Orders"}, {Name: "comments", Text: "Reviews"}},
	Customers: []string{"seller"},
})
err := staff.Init() // before the modules with these pages
```

### Config

| Field | Type | Default |
| --- | --- | --- |
| `Router` | `gin.IRouter` | required |
| `Auth` | `authapi.Authenticator` | required |
| `May` | `func(userID string, areas ...string) bool` | required; the area `"staff"` is the page for staff and roles |
| `Prefix` | `string` | `"/admin"` |
| `Title` | `string` | `"Staff"` |
| `HomeURL` `LoginURL` | `string` | `"/"` `"/login"` |
| `LogoutURL` | `string` | none = no button |
| `API` | `string` | `"/api/perm"`, routes of `auth-perm` |
| `Pages` | `[]Page` | none; `Name`, `URL`, `Group`, `Areas` |
| `Icons` | `map[string]string` | squares; icon of a group, the path of a 24x24 SVG |
| `Areas` | `[]Area` | none; ticks of a role, saved as the permission `manage` |
| `Customers` | `[]string` | none; roles that are not staff |
| `Overview` | `func(ctx, may func(areas ...string) bool) ([]Summary, error)` | none; boxes on the first page: `Name`, `URL`, `Areas`, `Numbers` |
| `Roles` | `func(ctx, userID string) ([]string, error)` | none; `perms.UserRoles`, shown on the first page |
| `Views` | `func(ctx, userID string) ([]string, error)` | none = no switch; the roles this person may look as, use `View` in `May` |
| `DB` `Dialect` `Table` | `*sql.DB` `string` `string` | none = memory of one server, `"sqlite"`, `"nz_staff_views"`; saves who looks as which role |
| `Scale` `Width` | `float64` `int` | `1`, `280`; `1.4`: all staff pages and the menu are bigger on a computer; pixels of the menu, one third of the window at most |
| `Lang` | `string` | `"en"`, `"km"`, `"vi"`, `"zh"` |
| `Languages` `LangOf` `LangAPI` | `[]Language{Code, Name, Flag}` `func(*gin.Context) string` `string` | none; a list in the menu, `lang.Lang` and `"/api/lang"` of `lang-api` |
| `LangTexts` | `map[string]map[string]string` | none; `{"km": {"Orders": "ការកុម្ម៉ង់"}}` |
| `Theme` | `string` | `"auto"`, `"light"`, `"dark"` |
| `Texts` | `map[string]string` | none; `{"Dashboard": "Start"}` |
| `CSS` | `string` | none; menu and own pages |
| `PageCSS` | `string` | none; pages in `Pages` |

## Custom

```go
staffui.Config{
	CSS: ":root{--nz-staff:#1f5fa8}", // top of the menu; --nz-staff-line, --nz-staff-text: the open page
	Roles: perms.UserRoles,
	Overview: func(ctx context.Context, may func(areas ...string) bool) ([]staffui.Summary, error) {
		return []staffui.Summary{{Name: "Shops", URL: "/sell/admin", Areas: []string{"sellers"}, Numbers: []staffui.Number{
			{Name: "Waiting", Value: "2", Wait: true}, // also on top
			{Name: "Approved", Value: "10"},
			{Name: "Rejected", Value: "1"},
		}}}, nil
	},
}
```

Look as another role, or as a customer:

```go
var staff *staffui.Module
staff = staffui.New(staffui.Config{
	Views: func(ctx context.Context, userID string) ([]string, error) {
		if !perms.IsRoot(userID) {
			return nil, nil
		}
		return []string{"admin", "cashier", "seller"}, nil // "customer" is always there
	},
	May: func(userID string, areas ...string) bool {
		if role := staff.View(userID); role != "" && perms.IsRoot(userID) {
			userID = role
		}
		return slices.ContainsFunc(append(areas, "perm"), func(area string) bool { return perms.Can(userID, area, "manage") })
	},
})
```

- The view belongs to the account: it changes all devices of this person, and ends with "Back to my role"; without `DB` also with a restart.
- Staff and roles cannot be changed while you look as another role.
- An element with the class `nz-bar` is hidden on staff pages.

## API

- `staffui.New(config Config) *Module`
- `(m *Module) Init() error`
- `(m *Module) Staff(userID string) bool`
- `(m *Module) View(userID string) string`: the role this person looks as, `""` = own rights

## Endpoints

| Method | Path | Returns |
| --- | --- | --- |
| `GET` | `/admin` | overview of the own work |
| `GET` | `/admin/staff` | staff and roles |
| `POST` | `/admin/view` form `role=cashier` | with `Views`: look as this role, empty = back |
| `GET` | `/admin/web/staff.js` `/admin/web/bar.js` | scripts |

## Who can do what

| Person | Staff pages | Staff and roles |
| --- | --- | --- |
| not signed in | sign-in page | sign-in page |
| customer | `403` | `403` |
| staff | pages of own areas | `403` |
| `admin` | all | look |
| `root` | all | add, remove, delete, make roles |

- The gate protects pages: your API routes need their own check.
- The staff list reads all accounts from `auth-perm`.
