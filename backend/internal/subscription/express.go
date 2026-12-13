package subscription

import (
	"crypto/sha1"
	"encoding/base64"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"gowave/internal/subtpl/ojson"
)

// The public subscription routes answer exactly like upstream's Express 5
// stack: res.send adds a charset to text types, a weak ETag and conditional
// GET handling.

// expressETag ports the etag package for a string body.
func expressETag(body []byte) string {
	if len(body) == 0 {
		return `W/"0-2jmj7l5rSw0yVb/vlWAYkK/YBwk"`
	}
	// Express requires SHA-1 over the complete representation for cache
	// revalidation. This digest is never used to store or verify credentials.
	sum := sha1.Sum(body)
	return `W/"` + strconv.FormatInt(int64(len(body)), 16) + "-" + base64.StdEncoding.EncodeToString(sum[:])[:27] + `"`
}

var noCachePattern = regexp.MustCompile(`(?:^|,)\s*?no-cache\s*?(?:,|$)`)

// expressFresh ports the fresh package (ETag validators only; Express sets
// no Last-Modified here).
func expressFresh(r *http.Request, etag, lastModified string) bool {
	modifiedSince := r.Header.Get("If-Modified-Since")
	noneMatch := r.Header.Get("If-None-Match")
	if modifiedSince == "" && noneMatch == "" {
		return false
	}
	if cacheControl := r.Header.Get("Cache-Control"); cacheControl != "" && noCachePattern.MatchString(cacheControl) {
		return false
	}
	if noneMatch != "" && noneMatch != "*" {
		if etag == "" {
			return false
		}
		stale := true
		for _, match := range strings.FieldsFunc(noneMatch, func(r rune) bool { return r == ' ' || r == ',' }) {
			if match == etag || match == "W/"+etag || "W/"+match == etag {
				stale = false
				break
			}
		}
		if stale {
			return false
		}
	}
	if modifiedSince != "" {
		last, err1 := http.ParseTime(lastModified)
		since, err2 := http.ParseTime(modifiedSince)
		if lastModified == "" || err1 != nil || err2 != nil || last.After(since) {
			return false
		}
	}
	return true
}

// expressSend ports res.status(status).type(contentType).send(string).
func expressSend(w http.ResponseWriter, r *http.Request, status int, contentType string, body string) {
	header := w.Header()
	// Response rules must never turn configuration data into active content.
	switch contentType {
	case "application/json":
		header.Set("Content-Type", "application/json; charset=utf-8")
	case "text/yaml":
		header.Set("Content-Type", "text/yaml; charset=utf-8")
	default:
		header.Set("Content-Type", "text/plain; charset=utf-8")
	}
	if header.Get("ETag") == "" {
		header.Set("ETag", expressETag([]byte(body)))
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (status >= 200 && status < 300 || status == http.StatusNotModified) &&
		expressFresh(r, header.Get("ETag"), header.Get("Last-Modified")) {
		status = http.StatusNotModified
	}
	if status == http.StatusNoContent || status == http.StatusNotModified {
		header.Del("Content-Type")
		header.Del("Content-Length")
		header.Del("Transfer-Encoding")
		body = ""
	} else {
		header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

// expressJSON ports res.status(status).json(value) for ojson values.
func expressJSON(w http.ResponseWriter, r *http.Request, status int, value any) {
	expressSend(w, r, status, "application/json", ojson.Stringify(value))
}

// nestError ports Nest's BaseExceptionFilter reply for an HttpException
// with a string message.
func nestError(w http.ResponseWriter, r *http.Request, status int, message string) {
	expressJSON(w, r, status, ojson.New("statusCode", float64(status), "message", message))
}
