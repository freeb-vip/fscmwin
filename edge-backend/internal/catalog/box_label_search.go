package catalog

import (
	"fmt"
	"net/url"
	"strings"
)

type BoxLabelSearchInfo struct {
	Kinds        []string `json:"kinds"`
	MatchMode    string   `json:"match_mode"`
	ExactLabelID uint     `json:"exact_label_id,omitempty"`
	ScannedCode  string   `json:"scanned_code,omitempty"`
	ResolvedVia  string   `json:"resolved_via,omitempty"`
}

func boxLabelSmartClause(keyword string, exact bool, kind string) (string, []any) {
	value := strings.TrimSpace(keyword)
	op := " = ? COLLATE NOCASE"
	if !exact {
		op = " LIKE ? ESCAPE '!'"
		value = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(value) + "%"
	}
	kindClause := "kind IN ('box_label','product','sku')"
	args := []any{}
	if kind != "" {
		kindClause = "kind=?"
		args = append(args, kind)
	}
	args = append(args, value)
	return "id IN (SELECT box_label_id FROM catalog_box_label_codes WHERE namespace_id=catalog_box_labels.namespace_id AND generation=catalog_box_labels.generation AND " + kindClause + " AND code" + op + ")", args
}

func (m *Manager) SmartBoxLabels(filter BoxLabelFilter) ([]BoxLabel, int64, *BoxLabelSearchInfo, error) {
	info := &BoxLabelSearchInfo{Kinds: []string{}, MatchMode: "exact", ScannedCode: filter.Keyword}
	if strings.TrimSpace(filter.Keyword) == "" {
		items, total, err := m.SearchBoxLabels(filter)
		return items, total, nil, err
	}
	keyword := smartBoxLabelKeyword(filter.Keyword)
	filter.Keyword, filter.SmartKeyword, filter.SmartExact = "", keyword, true
	for _, exact := range []bool{true, false} {
		filter.SmartExact = exact
		for _, kind := range []string{"box_label", "product", "sku"} {
			probe := filter
			probe.SmartKind = kind
			probe.Page = 1
			probe.PageSize = 1
			_, count, err := m.SearchBoxLabels(probe)
			if err != nil {
				return nil, 0, nil, err
			}
			master := false
			if exact && kind != "box_label" {
				status, e := m.Status()
				if e != nil {
					return nil, 0, nil, e
				}
				table := "catalog_products"
				if kind == "sku" {
					table = "catalog_skus"
				}
				var n int
				if e = m.store.db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE namespace_id=? AND generation=? AND code=? COLLATE NOCASE", m.cfg.NamespaceID, status.ActiveGeneration, keyword).Scan(&n); e != nil {
					return nil, 0, nil, e
				}
				master = n > 0
			}
			if count > 0 || master {
				info.Kinds = append(info.Kinds, kind)
			}
		}
		if len(info.Kinds) > 0 {
			break
		}
		info.MatchMode = "prefix"
	}
	items, total, err := m.SearchBoxLabels(filter)
	if err != nil {
		return nil, 0, nil, err
	}
	if filter.SmartExact && len(info.Kinds) == 1 && info.Kinds[0] == "box_label" {
		// Follow only a consistent lineage. Independent exact collisions remain a list.
		probe := filter
		probe.Page = 1
		probe.PageSize = 100
		candidates, count, e := m.SearchBoxLabels(probe)
		if e != nil {
			return nil, 0, nil, e
		}
		if count <= 100 {
			targets := map[uint]BoxLabel{}
			valid := true
			for _, candidate := range candidates {
				seen := map[uint]bool{}
				for candidate.AliasTargetBoxPlanID != nil && !seen[candidate.ID] {
					seen[candidate.ID] = true
					next, e := m.GetBoxLabel(*candidate.AliasTargetBoxPlanID)
					if e != nil || next == nil || seen[next.ID] {
						valid = false
						break
					}
					candidate = *next
				}
				targets[candidate.ID] = candidate
			}
			if valid && len(targets) == 1 {
				for id, target := range targets {
					info.ExactLabelID = id
					items = []BoxLabel{target}
					total = 1
					if !strings.EqualFold(keyword, target.LabelCode) && !strings.EqualFold(keyword, target.BoxUID) && !strings.EqualFold(keyword, target.BoxNo) {
						info.ResolvedVia = "adjustment_alias"
						for _, alias := range target.JifengAliases {
							if strings.EqualFold(keyword, alias) {
								info.ResolvedVia = "jifeng_mapping"
								break
							}
						}
					}
				}
			}
		}
	}
	return items, total, info, nil
}

// Refuse an old full generation rather than advertising incomplete search as v2.
func (m *Manager) ValidateBoxLabelManagement() error {
	status, err := m.Status()
	if err != nil {
		return err
	}
	var count int
	err = m.store.db.QueryRow(`SELECT COUNT(*) FROM catalog_box_labels WHERE namespace_id=? AND generation=? AND management_version<2`, m.cfg.NamespaceID, status.ActiveGeneration).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("边缘箱唛目录版本不完整，请升级中心与节点后执行全量同步")
	}
	return nil
}

func smartBoxLabelKeyword(raw string) string {
	value := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	field := ""
	if strings.HasPrefix(value, "FSCMBOX:v3|") {
		field = "c="
	} else if strings.HasPrefix(value, "FSCMBOX:v2|") {
		field = "u="
	}
	if field != "" {
		for _, part := range strings.Split(value, "|") {
			if strings.HasPrefix(part, field) {
				decoded, err := url.QueryUnescape(strings.TrimPrefix(part, field))
				if err == nil {
					return strings.TrimSpace(decoded)
				}
			}
		}
	}
	if strings.HasPrefix(value, "FSCMBOX:v1:") {
		return strings.TrimSpace(strings.TrimPrefix(value, "FSCMBOX:v1:"))
	}
	if strings.HasPrefix(value, "http") {
		if parsed, err := url.Parse(value); err == nil {
			if i := strings.LastIndex(parsed.Path, "/box/"); i >= 0 {
				return strings.Trim(parsed.Path[i+5:], "/")
			}
		}
	}
	if code, _, ok := strings.Cut(value, ","); ok && len(code) >= 8 && len(code) <= 20 {
		valid := true
		for _, c := range code {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				valid = false
			}
		}
		if valid {
			return code
		}
	}
	return value
}
