package main

// What an editor sends for a whole-number field (fix plan phase 5, step 47, code review R59): a JSON number or its text. The admin page
// sends a plain column as text ("1"), the GM's update-character as JSON; one reader answers both, for the Hit Points (vitalsEditFrom),
// the ability scores and the spent fields (setSpentField's indomitable_used, refused as text before).

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// wholeNumber reads v as a whole number: a float64 with no fraction (under a million either way), an int, a json.Number, a raw JSON value or
// a string of digits (spaces around it allowed). The builder's answers read it too (builder_checks_2024.go).
func wholeNumber(v interface{}) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e6 {
			return int(x), true
		}
	case int:
		return x, true
	case json.Number:
		if n, err := strconv.Atoi(x.String()); err == nil {
			return n, true
		}
	case json.RawMessage:
		var f interface{}
		if json.Unmarshal(x, &f) == nil {
			return wholeNumber(f)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n, true
		}
	}
	return 0, false
}
