package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresWrongMethodIsOneReply: a request with the wrong method gets the one 405 reply (methodNotAllowed,
// method_reply_2024.go): JSON with error method_not_allowed, a message naming the methods, and an Allow header. Before Dec 2 the
// same mistake was answered in five shapes (plain text "POST required" among them).
func TestPostgresWrongMethodIsOneReply(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "wrong method")
	for _, path := range []string{"/api/action", "/api/gm/stroke-of-luck", "/api/gm/kick-character"} {
		c, b := pgCall(t, "DELETE", path, tok, nil)
		if c != 405 || b["error"] != "method_not_allowed" || !strings.Contains(asString(b["message"]), "POST") {
			t.Errorf("DELETE %s: %d %v", path, c, b)
		}
	}
}

// TestNoOtherMethodReply: 405 is written only by methodNotAllowed (method_reply_2024.go); the battle map's own refusal of an
// operation keeps its error code. A 200 reply never carries an error.
func TestNoOtherMethodReply(t *testing.T) {
	re := regexp.MustCompile(`StatusMethodNotAllowed|WriteHeader\(405\)|writeJSONStatus\(\w+, 405\b|(StatusOK|\b200), map\[string\]interface\{\}\{"success": false, "error"`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "method_reply_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) && !strings.HasPrefix(strings.TrimSpace(l), "//") {
				t.Errorf("%s:%d answers a wrong method (or a 200 with an error) by hand: methodNotAllowed (method_reply_2024.go)", f, n+1)
			}
		}
	}
}

// TestNoOtherSignInRefusal: a request that fails the sign-in is refused by writeAuthError (auth_and_logging.go), with the help on
// how to sign in. Before Dec 2 seven class-feature routes wrote their own bare 401.
func TestNoOtherSignInRefusal(t *testing.T) {
	re := regexp.MustCompile(`"error": "unauthorized", "message": err\.Error\(\)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d refuses a sign-in by hand: writeAuthError (auth_and_logging.go)", f, n+1)
			}
		}
	}
}
