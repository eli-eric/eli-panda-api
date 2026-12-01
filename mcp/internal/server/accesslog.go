package server

import (
	"net/http"
	"time"

	"github.com/rs/zerolog"
)

// accessLog writes one log line per HTTP request. MCP requests carry their
// method and target in standard headers (Mcp-Method, Mcp-Name), so the log
// shows which tool was called without parsing the body. Health checks are
// logged at debug level only, because Docker polls them every few seconds.
//
// Never add the Authorization header or request bodies here.
func accessLog(logger zerolog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		level := zerolog.InfoLevel
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			level = zerolog.DebugLevel
		}

		event := logger.WithLevel(level).
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Int("status", rec.status).
			Dur("duration", time.Since(start))
		if v := r.Header.Get("Mcp-Method"); v != "" {
			event = event.Str("mcp_method", v)
		}
		if v := r.Header.Get("Mcp-Name"); v != "" {
			event = event.Str("mcp_name", v)
		}
		if v := r.Header.Get("Mcp-Protocol-Version"); v != "" {
			event = event.Str("mcp_protocol_version", v)
		}
		event.Msg("request")
	})
}

// statusRecorder remembers the status code written by the wrapped handler.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status = status
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.wroteHeader = true
	return r.ResponseWriter.Write(b)
}

// Flush passes flushes through, so streamed responses still work.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
