package main

import "time"

// The old paths ended on live at movedAliasesEndText (9 Dec 2026), but ~200 test files still use them as setup steps
// (/api/gm/..., /api/characters/auto-equip). The suite keeps them open; TestPostgresOldPathsEndAfterTheirDate sets its own end
// to test the 410.
//
// Why this hides nothing about production (review of 05f7818, page 7, asked to run the suite at the real cutoff): the cutoff only
// refuses an outside caller. movedAlias lets the server's own calls (serveAs: a resolved round's replay, a stand-in) through at any
// date, so no production path depends on the date; the 410 itself is TestPostgresOldPathsEndAfterTheirDate's. The old paths left in
// the fixtures are the tests' own requests, standing in for a client that hasn't moved yet.
func init() { movedAliasesEnd = time.Now().AddDate(100, 0, 0) }
