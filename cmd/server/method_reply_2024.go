package main

// The one reply to a request with the wrong HTTP method (Dec 2, 2026; guard TestNoOtherMethodReply). Before, about 180 routes
// answered 405 in five shapes: plain text "POST required", JSON {"error": "POST required"}, JSON {"error": "method_not_allowed"} with
// or without a message, and a bare status. Now every one is JSON {"error": "method_not_allowed", "message": "Use POST."} with an
// Allow header naming the methods the route takes.

import (
	"net/http"
	"strings"
)

// methodNotAllowed answers 405 for a route that takes the allowed methods (none named: the message says only that the method is
// wrong).
func methodNotAllowed(w http.ResponseWriter, allowed ...string) {
	methodNotAllowedHint(w, "", allowed...)
}

// methodNotAllowedHint is methodNotAllowed with a usage hint after the methods ("POST /api/campaigns/{id}/gm/scene {...}").
func methodNotAllowedHint(w http.ResponseWriter, hint string, allowed ...string) {
	msg := "This route doesn't take that method."
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		msg = "Use " + strings.Join(allowed, " or ") + "."
	}
	if hint != "" {
		msg += " " + hint
	}
	writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed", "message": msg})
}
