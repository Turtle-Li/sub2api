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
