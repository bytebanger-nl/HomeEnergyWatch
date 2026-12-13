package server

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytebanger-nl/homeenergywatch/internal/thermal"
)

// An internal failure is a 500 with its own text, never the 503 text of a
// missing service; the user's mistakes keep their own codes.
func TestThermalErrorCodes(t *testing.T) {
	s := &Server{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, c := range []struct {
		err  error
		code int
		msg  string
	}{
		{errors.New("disk full"), http.StatusInternalServerError, msgThermalFailed},
		{thermal.ErrNotFound, http.StatusNotFound, msgZoneNotFound},
		{thermal.ErrStale, http.StatusConflict, msgZoneStale},
	} {
		w := httptest.NewRecorder()
		s.thermalError(w, c.err)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.msg) || strings.Contains(w.Body.String(), msgNoThermal) {
			t.Fatalf("%v: %d %s", c.err, w.Code, w.Body)
		}
	}
}
