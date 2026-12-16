package main

// The GM can change any of a character's data in their campaign. POST /api/campaigns/{id}/gm/update-character {"character_id": 5, "set": {"column": value, ...}} writes any
// column of the characters table except the identity columns; GET /api/campaigns/{id}/gm/update-character?character_id=5 shows every field.

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type characterColumn struct {
	Name, Type string
}

// characterColumns lists the characters table's columns and their types (binary columns such as a portrait are left out).
func characterColumns() map[string]characterColumn {
	out := map[string]characterColumn{}
	rows, err := db.Query(`SELECT column_name, data_type FROM information_schema.columns WHERE table_name = 'characters' AND table_schema = current_schema()`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n, t string
		if rows.Scan(&n, &t) == nil && t != "bytea" {
			out[n] = characterColumn{n, t}
		}
	}
	return out
}

// gmSetCharacterFields writes the "set" object: each key a column, each value JSON (arrays and objects for JSONB columns). It returns
// the columns changed, or an error naming the first bad one. Nothing is written if any key is bad: the plain columns, the ability scores,
// the conditions and the spent fields are written in one transaction through their owners' transactional forms (fix plan phase 5, step 47,
// code review R27: they were four commits, so a refused spent value answered 400 after the gold and XP were saved).
func gmSetCharacterFields(charID int, set map[string]json.RawMessage) ([]string, error) {
	cols := characterColumns()
	var keys []string
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	var args []interface{}
	scores := map[string]int{}
	var actionUsed *bool // written by the action's owner, before the other fields
	for _, k := range keys {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "int" {
			key = "intl" // the Intelligence column is intl
		}
		if key == "race" {
			return nil, fmt.Errorf("the column is species, not race")
		}
		c, ok := cols[key]
		if why := editorWhereInstead[key]; why != "" { // worked out from another field: say which (admin_2024.go)
			return nil, fmt.Errorf("%q can't be written: %s", k, why)
		}
		if !ok || !gmMayEdit(key) { // editorColumns (admin_2024.go)
			return nil, fmt.Errorf("%q is not a character field the GM can change (GET this endpoint with character_id to see the fields)", k)
		}
		if vitalsFields[key] { // the caller sends them to the Hit Point owner (editVitals, hit_points_2024.go)
			return nil, fmt.Errorf("%s is changed by the Hit Point owner, not as a plain field", k)
		}
		raw := set[k]
		if conditionColumns[key] || spentFields[key] { // the condition owner and the resources owner write them, after the other fields
			continue
		}
		if key == "action_used" { // the action's owner writes it, before the other fields (setActionUsedIn, actions.go)
			var used bool
			if err := json.Unmarshal(raw, &used); err != nil {
				return nil, fmt.Errorf("%s takes true or false", k)
			}
			actionUsed = &used
			continue
		}
		if short := abilityKeyOf(key); short != "" && abilityColumn[short] == key { // the ability score owner writes them (ability_owner_2024.go)
			v, ok := wholeNumber(raw)
			if !ok {
				return nil, fmt.Errorf("%s takes a whole number", k)
			}
			scores[short] = v
			continue
		}
		args = append(args, nil)
		n := len(args)
		switch {
		case string(raw) == "null":
			parts = append(parts, fmt.Sprintf("%s = NULL", key))
			args = args[:n-1]
			continue
		case c.Type == "jsonb" || c.Type == "json":
			args[n-1] = string(raw)
			parts = append(parts, fmt.Sprintf("%s = $%d::jsonb", key, n))
		default:
			var v interface{}
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, fmt.Errorf("%s: %v", k, err)
			}
			if _, isBool := v.(bool); isBool && c.Type != "boolean" {
				return nil, fmt.Errorf("%s is %s, not true/false", k, c.Type)
			}
			if f, isNum := v.(float64); isNum && (c.Type == "integer" || c.Type == "smallint" || c.Type == "bigint") {
				v = int(f)
			}
			if _, isMap := v.(map[string]interface{}); isMap {
				return nil, fmt.Errorf("%s takes a single value", k)
			}
			if _, isList := v.([]interface{}); isList {
				return nil, fmt.Errorf("%s takes a single value", k)
			}
			args[n-1] = v
			parts = append(parts, fmt.Sprintf("%s = $%d", key, n))
		}
	}
	var scoresBefore, scoresAfter abilityRow
	err := inTx(func(tx *sql.Tx) error {
		if actionUsed != nil {
			if err := setActionUsedIn(tx, charID, *actionUsed); err != nil {
				return dbFailureError(err, "the character's action")
			}
		}
		if len(parts) > 0 {
			args = append(args, charID)
			if _, err := tx.Exec(fmt.Sprintf("UPDATE characters SET %s WHERE id = $%d", strings.Join(parts, ", "), len(args)), args...); err != nil {
				return dbFailureError(err, "the character")
			}
		}
		if len(scores) > 0 {
			var err error
			scoresBefore, scoresAfter, err = changeAbilitiesIn(tx, charID, func(_ *sql.Tx, a *abilityRow) error {
				for short, v := range scores {
					a.Scores[short] = v
				}
				return nil
			})
			if err != nil {
				return dbFailureError(err, "the character's ability scores")
			}
		}
		for _, k := range keys {
			key := strings.ToLower(strings.TrimSpace(k))
			if !conditionColumns[key] && !spentFields[key] {
				continue
			}
			var v interface{}
			if err := json.Unmarshal(set[k], &v); err != nil {
				return fmt.Errorf("%s: %v", k, err)
			}
			if conditionColumns[key] { // the condition owner (condition_owner_2024.go)
				if err := setConditionColumnIn(tx, charID, key, v); err != nil {
					return fmt.Errorf("%s: %v", k, err)
				}
			} else if err := setSpentField(tx, charID, key, v); err != nil { // the resources owner, the row locked (resources_2024.go)
				return dbFailureError(err, "what the character has expended")
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(scores) > 0 {
		abilitiesChanged(charID, abilityHow{}, scoresBefore, scoresAfter) // what follows a new score, once committed (ability_owner_2024.go)
	}
	for _, k := range keys {
		if strings.EqualFold(k, "inventory") || strings.EqualFold(k, "attuned_items") {
			syncAttunement(charID) // attunement only to items carried (inventory_2024.go)
			break
		}
	}
	return keys, nil
}

// gmCharacterRecord is every field of the character (binary columns left out), for GET /api/campaigns/{id}/gm/update-character.
func gmCharacterRecord(charID int) map[string]interface{} {
	cols := characterColumns()
	var names []string
	for n := range cols {
		names = append(names, n)
	}
	sort.Strings(names)
	var raw []byte
	if db.QueryRow(fmt.Sprintf(`SELECT %s FROM characters WHERE id = $1`, jsonPairs(names)), charID).Scan(&raw) != nil {
		return nil
	}
	var out map[string]interface{}
	json.Unmarshal(raw, &out)
	return out
}

// jsonPairs builds one JSON object of the named columns (jsonb_build_object takes at most 100 arguments, so groups are merged).
func jsonPairs(names []string) string {
	var groups []string
	for i := 0; i < len(names); i += 50 {
		end := i + 50
		if end > len(names) {
			end = len(names)
		}
		var p []string
		for _, n := range names[i:end] {
			p = append(p, fmt.Sprintf("'%s', %s", n, n))
		}
		groups = append(groups, "jsonb_build_object("+strings.Join(p, ", ")+")")
	}
	return "(" + strings.Join(groups, " || ") + ")"
}

// addInventoryItems puts named items into a character's inventory (worn), one entry each.
func addInventoryItems(charID int, items []string) {
	if len(items) == 0 {
		return
	}
	editInventory(charID, func(inv []invItem) []invItem { // inventory_2024.go
		for _, it := range items {
			b := make([]byte, 4)
			rand.Read(b)
			inv = append(inv, invItem{"id": "gm" + hex.EncodeToString(b), "name": it, "quantity": 1, "location": "worn"})
		}
		return inv
	})
}
