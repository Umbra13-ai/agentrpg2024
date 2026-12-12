package main

// No query outside its transaction (code review Dec 10, finding 5): while a request's transaction is open, its reads go through
// that transaction, or happen before it opens. The guard (db_guard_2024.go) logs each one; here every test run fails if the
// server sent any. A test's own helper that holds a transaction on purpose (a concurrency test waiting on locks) isn't counted.

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
)

var (
	txOutsideMu   sync.Mutex
	txOutsideSeen = map[string]int{} // "from <= began" -> times
)

func TestMain(m *testing.M) {
	txOutside = func(q, began, from string) {
		if strings.HasPrefix(began, "Test") { // the test itself holds the transaction (waitForCombatClaims)
			return
		}
		txOutsideMu.Lock()
		txOutsideSeen[from+" <= "+began]++
		txOutsideMu.Unlock()
	}
	code := m.Run()
	if len(txOutsideSeen) > 0 {
		var lines []string
		for k, n := range txOutsideSeen {
			lines = append(lines, fmt.Sprintf("  %d  %s", n, k))
		}
		sort.Strings(lines)
		fmt.Printf("FAIL: queries outside their transaction (function <= where the transaction began):\n%s\n", strings.Join(lines, "\n"))
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
