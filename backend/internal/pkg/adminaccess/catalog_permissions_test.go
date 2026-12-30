package adminaccess

import "testing"

func TestDispatchMediaPricePermission(t *testing.T) {
	p := Policy{GlobalPermissions: []string{"dispatch.apply.media_price"}}
	if !RouteAllowed(p, "POST", "/api/v1/admin/dispatch/apply") || RouteAllowed(p, "POST", "/api/v1/admin/dispatch/rollback") {
		t.Fatal("media price permission must grant apply but not rollback")
	}
	p.FullAccess = true
	if RouteAllowed(p, "POST", "/api/v1/admin/dispatch/apply") {
		t.Fatal("full access must not grant dispatch access")
	}
}

func TestScopedPermissionCatalogRequiresExplicitGrant(t *testing.T) {
	for _, id := range []string{"accounts.identity.read", "accounts.usage.read", "accounts.options.write", "accounts.rate.write", "groups.list.read", "groups.capacity.read", "openai.tokens.refresh"} {
		found := false
		for _, entry := range PermissionCatalog() {
			if entry.ID == id {
				found = true
			}
		}
		if !found {
			t.Errorf("权限未登记: %s", id)
		}
	}
	if RouteAllowed(Policy{}, "POST", "/api/v1/admin/openai/refresh-token") {
		t.Fatal("旧策略不得继承新增权限")
	}
}

func TestGalleryAutoLikePermissionIsExact(t *testing.T) {
	p := Policy{GlobalPermissions: []string{"gallery.auto_like"}}
	for _, route := range []struct {
		method string
		path   string
	}{
		{method: "GET", path: "/api/v1/admin/gallery/auto-like/candidates"},
		{method: "GET", path: "/api/v1/admin/gallery/auto-like/summary"},
		{method: "POST", path: "/api/v1/admin/gallery/items/:public_id/seed-like"},
		{method: "DELETE", path: "/api/v1/admin/gallery/items/:public_id/seed-like"},
	} {
		if !RouteAllowed(p, route.method, route.path) {
			t.Fatalf("gallery.auto_like permission must grant %s %s", route.method, route.path)
		}
	}
	for _, route := range []struct {
		method string
		path   string
	}{
		{method: "GET", path: "/api/v1/admin/gallery/items"},
		{method: "POST", path: "/api/v1/admin/gallery/items/:public_id/status"},
		{method: "POST", path: "/api/v1/admin/gallery/users/:user_id/ban"},
		{method: "DELETE", path: "/api/v1/admin/gallery/users/:user_id/ban"},
	} {
		if RouteAllowed(p, route.method, route.path) {
			t.Fatalf("gallery.auto_like permission must not grant unrelated %s %s", route.method, route.path)
		}
	}
	if RouteAllowed(Policy{}, "GET", "/api/v1/admin/gallery/auto-like/candidates") {
		t.Fatal("empty policy must not grant gallery auto-like access")
	}
}

func TestModelTraceExternalProbePermissionIsExact(t *testing.T) {
	p := Policy{GlobalPermissions: []string{"modeltrace.external_probe"}}
	for _, route := range []struct {
		method string
		path   string
	}{
		{method: "GET", path: "/api/v1/admin/modeltrace/external/challenges"},
		{method: "POST", path: "/api/v1/admin/modeltrace/external/analyze"},
		{method: "GET", path: "/api/v1/admin/modeltrace/external/monitors"},
		{method: "DELETE", path: "/api/v1/admin/modeltrace/external/monitors/:target_key"},
	} {
		if !RouteAllowed(p, route.method, route.path) {
			t.Fatalf("external probe permission must grant %s %s", route.method, route.path)
		}
	}
	for _, route := range []struct {
		method string
		path   string
	}{
		{method: "GET", path: "/api/v1/admin/modeltrace/monitors"},
		{method: "GET", path: "/api/v1/admin/modeltrace/global-config"},
		{method: "POST", path: "/api/v1/admin/modeltrace/accounts/1/models/run"},
	} {
		if RouteAllowed(p, route.method, route.path) {
			t.Fatalf("external probe permission must not grant unrelated %s %s", route.method, route.path)
		}
	}
	if RouteAllowed(Policy{}, "GET", "/api/v1/admin/modeltrace/external/challenges") {
		t.Fatal("empty policy must not grant external probe access")
	}
}
