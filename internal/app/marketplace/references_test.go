package marketplace

import "testing"

func TestDataReferencesProtectInstalledAndRetainedProviders(t *testing.T) {
	var h testHost
	h.start(t)
	plan := h.preview(t, nil)
	h.command(t, "POST", "/install", plan.confirmation(), "")
	_, err := h.db.Exec("INSERT INTO backend_references(consumer_id,provider_id,value) VALUES(?,?,?)", appID, themeID, []byte(`{"items":["example"]}`))
	check(t, err)
	for _, id := range []string{themeID, appID} {
		_, err = h.db.Exec("INSERT INTO backend_storage(plugin_id,key,value) VALUES(?,?,?)", id, "config", []byte("true"))
		check(t, err)
	}
	remove := func(id, data, issue string) {
		t.Helper()
		h.command(t, "POST", "/uninstall", map[string]any{"pluginId": id, "revision": h.market.snapshot().impact(id).Revision, "data": data}, issue)
	}
	clear := func(id, issue string) {
		t.Helper()
		h.command(t, "POST", "/clear-data", map[string]any{"pluginId": id}, issue)
	}
	assertCounts := func(references, records int) {
		t.Helper()
		var refs, stored int
		check(t, h.db.QueryRow("SELECT (SELECT COUNT(*) FROM backend_references), (SELECT COUNT(*) FROM backend_storage)").Scan(&refs, &stored))
		if refs != references || stored != records {
			t.Fatalf("refs=%d records=%d", refs, stored)
		}
	}
	remove(themeID, "clear", "MARKETPLACE_PLUGIN_DATA_REFERENCED")
	assertCounts(1, 2)
	if !h.market.snapshot()[themeID].running() {
		t.Fatal("rejected removal affected provider")
	}
	remove(themeID, "keep", "")
	if h.market.snapshot()[appID].running() {
		t.Fatal("provider removed without deactivating consumer")
	}
	remove(appID, "keep", "")
	clear(themeID, "MARKETPLACE_PLUGIN_DATA_REFERENCED")
	assertCounts(1, 2)
	_, err = h.db.Exec("CREATE TRIGGER storage_busy BEFORE DELETE ON backend_storage BEGIN SELECT RAISE(ABORT,'busy'); END")
	check(t, err)
	clear(appID, "MARKETPLACE_PLUGIN_DATA_CLEAR_FAILED")
	assertCounts(1, 2)
	_, err = h.db.Exec("DROP TRIGGER storage_busy")
	check(t, err)
	clear(appID, "")
	assertCounts(0, 1)
	clear(themeID, "")
	assertCounts(0, 0)
}
