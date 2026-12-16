package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestNoSentenceErrorCodes: a refusal's "error" is a code (snake_case: "character_id_required", "invalid_slot"); what a reader is told
// goes in "message" (PROJECT_STANDARDS.md §3: a 4xx with a code). Dec 3: 35 replies carried a sentence as the code.
func TestNoSentenceErrorCodes(t *testing.T) {
	re := regexp.MustCompile(`"error":\s*"([^"]*)"`)
	code := regexp.MustCompile(`^[a-z0-9_]+$`)
	files, _ := os.ReadDir(".")
	for _, f := range files {
		n := f.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || n == "method_reply_2024.go" {
			continue
		}
		b, _ := os.ReadFile(n)
		for i, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "//") {
				continue
			}
			for _, m := range re.FindAllStringSubmatch(l, -1) {
				if m[1] != "" && !code.MatchString(m[1]) {
					t.Errorf("%s:%d: \"error\" is %q, not a code: put the sentence in \"message\"", n, i+1, m[1])
				}
			}
		}
	}
}
