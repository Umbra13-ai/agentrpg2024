package main

import "time"

// The old paths ended on live at movedAliasesEndText (9 Dec 2026), but ~200 test files still use them as setup steps
// (/api/gm/..., /api/characters/auto-equip). The suite keeps them open; TestPostgresOldPathsEndAfterTheirDate sets its own end
// to test the 410.
func init() { movedAliasesEnd = time.Now().AddDate(100, 0, 0) }
