package catalog

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestSmartBoxLabelsMixedExactPrefixAndHistory(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	generation, err := store.BeginFullSync(1)
	if err != nil {
		t.Fatal(err)
	}
	labels := []BoxLabel{
		{ID: 1, ContractVersion: 2, DetailComplete: true, LabelCode: "ABC001", CreatedAt: time.Now(), LookupAliases: []string{"JF001"}, JifengAliases: []string{"JF001"}, SKUItems: []BoxLabelSKUItem{{SKUID: 1, SKUCode: "SKU_1", ProductCode: "P-1", ProductID: 1}}, LifecycleEvents: json.RawMessage(`[{"action":"created"}]`)},
		{ID: 2, ContractVersion: 2, DetailComplete: true, LabelCode: "ABC002", IsMixed: true, SKUItems: []BoxLabelSKUItem{{SKUID: 1, SKUCode: "SKU_1", ProductCode: "P-1", ProductID: 1}, {SKUID: 2, SKUCode: "SKU_2", ProductCode: "P-2", ProductID: 2}}},
	}
	if err = store.UpsertBoxLabels(1, generation, labels); err != nil {
		t.Fatal(err)
	}
	if err = store.FinishFullSync(1, generation, 1); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Config{NamespaceID: 1, NodeID: "edge-1"}, store)
	for _, tc := range []struct {
		query string
		count int64
		exact uint
		mode  string
	}{
		{"ABC", 2, 0, "prefix"}, {"ABC001", 1, 1, "exact"}, {"JF001", 1, 1, "exact"}, {"SKU_1", 2, 0, "exact"}, {"P-2", 1, 0, "exact"}, {"SKU%", 0, 0, "prefix"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			_, total, info, err := m.SmartBoxLabels(BoxLabelFilter{Keyword: tc.query, Page: 1, PageSize: 20})
			if err != nil {
				t.Fatal(err)
			}
			if tc.query == "JF001" && info.ResolvedVia != "jifeng_mapping" {
				t.Fatal("lost alias origin")
			}
			if total != tc.count || info.ExactLabelID != tc.exact || info.MatchMode != tc.mode {
				t.Fatalf("total=%d info=%+v", total, info)
			}
		})
	}
	label, err := store.GetBoxLabel(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(label.LifecycleEvents) == 0 || !label.DetailComplete {
		t.Fatal("detail fields lost during persistence")
	}
	label.LookupAliases = nil
	body, _ := json.Marshal(label)
	if err = store.ApplyChanges(1, []Change{{Revision: 2, EntityType: "box_label", Action: "upsert", EntityID: 1, Payload: body}}, 2); err != nil {
		t.Fatal(err)
	}
	_, total, _, err := m.SmartBoxLabels(BoxLabelFilter{Keyword: "JF001"})
	if err != nil || total != 0 {
		t.Fatalf("invalidated alias still searchable: %d %v", total, err)
	}
}

func TestManagementCacheUpgradeAndPartialListProtection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := store.BeginFullSync(1)
	if err != nil {
		t.Fatal(err)
	}
	label := BoxLabel{ID: 1, ContractVersion: 2, DetailComplete: true, LabelCode: "BOX1", LookupAliases: []string{"OLD1"}, SKUItems: []BoxLabelSKUItem{{SKUID: 1, ProductCode: "P1", SKUCode: "S1"}}}
	if err = store.UpsertBoxLabels(1, generation, []BoxLabel{label}); err != nil {
		t.Fatal(err)
	}
	if err = store.FinishFullSync(1, generation, 1); err != nil {
		t.Fatal(err)
	}
	if err = store.CacheBoxLabels(1, []BoxLabel{{ID: 1, LabelCode: "BOX1", ContractVersion: 2}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetBoxLabel(1, 1)
	if err != nil || !got.DetailComplete {
		t.Fatalf("partial cache replaced detail: %+v %v", got, err)
	}
	// Model a database produced before the normalized code index was introduced.
	if _, err = store.db.Exec(`DELETE FROM catalog_box_label_codes`); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m := NewManager(Config{NamespaceID: 1, NodeID: "edge-1"}, store)
	if err = m.ValidateBoxLabelManagement(); err != nil {
		t.Fatal(err)
	}
	_, total, info, err := m.SmartBoxLabels(BoxLabelFilter{Keyword: "OLD1"})
	if err != nil || total != 1 || info.ExactLabelID != 1 {
		t.Fatalf("upgrade lost search: %d %+v %v", total, info, err)
	}
	if err = store.UpsertBoxLabels(1, generation, []BoxLabel{{ID: 2, LabelCode: "LEGACY"}}); err != nil {
		t.Fatal(err)
	}
	if err = m.ValidateBoxLabelManagement(); err == nil {
		t.Fatal("incomplete generation advertised as complete")
	}
	if err = store.ApplyChanges(1, nil, 2); err != nil {
		t.Fatal(err)
	}
	status, _ := store.Status(1)
	if status.LastSuccessfulSyncAt.Before(status.LastFullSyncAt) {
		t.Fatal("delta freshness not advanced")
	}
}

func TestSmartKeywordPreservesOrdinarySKUsAndQRIdentityPrecedence(t *testing.T) {
	for raw, want := range map[string]string{"TSKU001": "TSKU001", "SKU,A": "SKU,A", "FSCMBOX:v3|c=BOX1|u=unrelated": "BOX1", "FSCMBOX:v2|u=UID1|c=other": "UID1", "FSCMBOX:v1:UID1": "UID1", "https://example.test/box/UID1": "UID1"} {
		if got := smartBoxLabelKeyword(raw); got != want {
			t.Errorf("%s: got %s, want %s", raw, got, want)
		}
	}
}
