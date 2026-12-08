package main

// The report-only Content Security Policy (security queue, Dec 7): every page also sends Content-Security-Policy-Report-Only with the
// sources the site is known to use (its own scripts and styles, inline ones, Google Fonts, the Tailwind and Swagger UI scripts from their
// CDNs). A browser blocks nothing for it; it reports what falls outside to POST /api/csp-report, which logs each distinct report once
// (the directive, the blocked source's origin and the page's path: never a query string). When the reports show nothing unexpected the
// policy can be enforced (with the CDN scripts, which the owner's desktop page loads, decided first).

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"sync"
)

const cspReportOnly = "default-src 'self'; script-src 'self' 'unsafe-inline' https://cdn.tailwindcss.com https://unpkg.com; " +
	"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com https://unpkg.com; font-src 'self' https://fonts.gstatic.com data:; " +
	"img-src 'self' data: blob:; connect-src 'self'; media-src 'self' blob:; frame-ancestors 'none'; base-uri 'self'; object-src 'none'; " +
	"form-action 'self'; report-uri /api/csp-report"

var cspSeen = struct {
	sync.Mutex
	keys map[string]bool
}{keys: map[string]bool{}}

const cspSeenMax = 500 // distinct reports kept in memory; past it, new ones are no longer logged until a restart

// cspOrigin: a URL's scheme and host, or its keyword ("inline", "eval", "data"); never its path or query.
func cspOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		if len(raw) > 40 {
			raw = raw[:40]
		}
		return raw
	}
	return u.Scheme + "://" + u.Host
}

// handleCSPReport godoc
// @Summary A browser's Content Security Policy report
// @Description Where browsers send what the report-only policy (Content-Security-Policy-Report-Only on every reply) would have blocked. Not for agents. The report's directive, the blocked source's origin and the page's path are logged once each; the reply is always 200 {"received": true}.
// @Tags Info
// @Accept json
// @Success 200 {object} map[string]interface{} "received"
// @Router /csp-report [post]
func handleCSPReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	var rep struct {
		Report struct {
			Document  string `json:"document-uri"`
			Violated  string `json:"violated-directive"`
			Effective string `json:"effective-directive"`
			Blocked   string `json:"blocked-uri"`
		} `json:"csp-report"`
	}
	if json.Unmarshal(body, &rep) == nil && (rep.Report.Blocked != "" || rep.Report.Violated != "") {
		dir := rep.Report.Effective
		if dir == "" {
			dir = rep.Report.Violated
		}
		page := ""
		if u, err := url.Parse(rep.Report.Document); err == nil {
			page = u.Path
		}
		blocked := cspOrigin(rep.Report.Blocked)
		key := dir + " " + blocked + " " + page
		cspSeen.Lock()
		fresh := !cspSeen.keys[key] && len(cspSeen.keys) < cspSeenMax
		if fresh {
			cspSeen.keys[key] = true
		}
		cspSeen.Unlock()
		if fresh {
			log.Printf("csp report-only: %s would block %s on %s", dir, blocked, page)
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"received": true})
}
