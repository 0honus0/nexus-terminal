package marketplace

import (
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime"
)

func TestDataReferencesProtectInstalledAndRetainedProviders(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	ctx := t.Context()
	tx, err := h.db.BeginTx(ctx, nil)
	check(t, err)
	defer tx.Rollback()
	check(t, runtime.RestoreReference(ctx, tx, appID, themeID, []byte(`{"items":["example"]}`)))
	check(t, tx.Commit())
	for _, id := range []string{themeID, appID} {
		check(t, h.backends.Storage.Set(ctx, id, "config", []byte("true")))
	}
	remove := func(id, data, issue string) {
		t.Helper()
		h.command(t, "POST", "/uninstall", map[string]any{"pluginId": id, "revision": h.market.snapshot().impact(id).Revision, "data": data}, issue)
	}
	clear := func(id, issue string) {
		t.Helper()
		h.command(t, "POST", "/clear-data", map[string]any{"pluginId": id}, issue)
	}
	assertData := func(referenced bool, app, theme string) {
		t.Helper()
		tx, err := h.db.BeginTx(ctx, nil)
		check(t, err)
		defer tx.Rollback()
		refs, err := runtime.HasReferences(ctx, tx, themeID)
		check(t, err)
		check(t, tx.Rollback())
		if refs != referenced {
			t.Fatalf("referenced=%t, want %t", refs, referenced)
		}
		h.assertStored(t, appID, "config", app)
		h.assertStored(t, themeID, "config", theme)
	}
	remove(themeID, "clear", "MARKETPLACE_PLUGIN_DATA_REFERENCED")
	assertData(true, "true", "true")
	if !h.market.snapshot()[themeID].running() {
		t.Fatal("rejected removal affected provider")
	}
	remove(themeID, "keep", "")
	if h.market.snapshot()[appID].running() {
		t.Fatal("provider removed without deactivating consumer")
	}
	remove(appID, "keep", "")
	clear(themeID, "MARKETPLACE_PLUGIN_DATA_REFERENCED")
	assertData(true, "true", "true")
	// Fail at commit, after references and storage have been cleared in the transaction.
	_, err = h.db.Exec(`PRAGMA foreign_keys=ON;
        CREATE TABLE guard(plugin_id TEXT REFERENCES market_retained(plugin_id) DEFERRABLE INITIALLY DEFERRED);
        INSERT INTO guard VALUES (?)`, appID)
	check(t, err)
	clear(appID, "MARKETPLACE_PLUGIN_DATA_CLEAR_FAILED")
	assertData(true, "true", "true")
	_, err = h.db.Exec("DROP TABLE guard")
	check(t, err)
	clear(appID, "")
	assertData(false, "", "true")
	clear(themeID, "")
	assertData(false, "", "")
}
