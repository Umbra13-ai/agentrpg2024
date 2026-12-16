package main

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// testStamp is the one source of the numbers tests put in names, slugs, keys, addresses and emails that must not repeat. The
// server keeps character names, account names and slugs unique, so a repeat refuses the test's own setup (two runs on Dec 13
// 2026 failed on character_name_taken). A random start per test run plus a counter: two calls never repeat within a run, and a
// later run on a database that kept earlier rows starts somewhere else. The clock does neither: on Windows it often moves in whole
// milliseconds, so the nanoseconds repeat.
var (
	testStampBase = rand.Int64N(1e9)
	testStampSeq  atomic.Int64
)

func testStamp() int64 { return (testStampBase + testStampSeq.Add(1)) % 1e9 }

// TestNoOtherTestStamp: no test makes its own "unique" number from the clock; it calls testStamp.
func TestNoOtherTestStamp(t *testing.T) {
	files, _ := filepath.Glob("*_test.go")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "time.Now()."+"UnixNano()") {
			t.Errorf("%s makes a number from the clock; use testStamp() (test_stamp_test.go)", f)
		}
	}
}
