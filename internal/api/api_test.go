package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/origamiking3612/desk-lights-api/internal/ble"
	"github.com/origamiking3612/desk-lights-api/internal/controller"
)

type fakeControl struct {
	calls []string
	err   error
}

func (c *fakeControl) Power(_ context.Context, on bool) error {
	c.calls = append(c.calls, fmt.Sprintf("power %t", on))
	return c.err
}

func (c *fakeControl) Color(_ context.Context, color controller.Color) error {
	c.calls = append(c.calls, fmt.Sprintf("color %d %d %d", color.R, color.G, color.B))
	return c.err
}

func (c *fakeControl) Brightness(_ context.Context, percent uint8) error {
	c.calls = append(c.calls, fmt.Sprintf("brightness %d", percent))
	return c.err
}

func (c *fakeControl) Status() controller.Status { return controller.Status{} }

func request(handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestCommands(t *testing.T) {
	for _, tc := range []struct {
		path string
		body string
		err  error
		want int
		call string
	}{
		{"/lights/on", "", nil, 200, "power true"},
		{"/lights/off", "", nil, 200, "power false"},
		{"/lights/color", `{"r":128,"g":0,"b":255}`, nil, 200, "color 128 0 255"},
		{"/lights/color", `{"r":256,"g":0,"b":0}`, nil, 400, ""},
		{"/lights/color", `{"r":-1,"g":0,"b":0}`, nil, 400, ""},
		{"/lights/color", `{"r":1,"g":0}`, nil, 400, ""},
		{"/lights/color", `{"r":1,"g":0,"b":0,"w":1}`, nil, 400, ""},
		{"/lights/color", `{"r":1,"g":0,"b":0} x`, nil, 400, ""},
		{"/lights/color", "", nil, 400, ""},
		{"/lights/brightness", `{"brightness":1}`, nil, 200, "brightness 1"},
		{"/lights/brightness", `{"brightness":100}`, nil, 200, "brightness 100"},
		{"/lights/brightness", `{"brightness":0}`, nil, 400, ""},
		{"/lights/brightness", `{"brightness":101}`, nil, 400, ""},
		{"/lights/brightness", `{}`, nil, 400, ""},
		{"/lights/brightness", "", nil, 400, ""},
		{"/lights/on", "", controller.ErrBusy, 429, "power true"},
		{"/lights/on", "", ble.ErrUnavailable, 503, "power true"},
		{"/lights/on", "", ble.ErrWrite, 502, "power true"},
		{"/lights/on", "", fmt.Errorf("%w: %w", ble.ErrWrite, context.DeadlineExceeded), 504, "power true"},
	} {
		t.Run(fmt.Sprint(tc.path, tc.body, tc.want), func(t *testing.T) {
			control := &fakeControl{calls: nil, err: tc.err}
			handler := New(control, "secret", time.Second)
			for _, token := range []string{"", "wrong"} {
				if w := request(handler, http.MethodPost, tc.path, tc.body, token); w.Code != 401 || len(control.calls) != 0 {
					t.Fatalf("token %q accepted", token)
				}
			}
			w := request(handler, http.MethodPost, tc.path, tc.body, "secret")
			if got := strings.Join(control.calls, ","); w.Code != tc.want || got != tc.call {
				t.Fatalf("status %d, calls %q, body %s", w.Code, got, w.Body)
			}
		})
	}
}

func TestReadiness(t *testing.T) {
	handler := New(&fakeControl{calls: nil, err: nil}, "secret", time.Second)
	for path, want := range map[string]int{"/healthz": 200, "/readyz": 503, "/status": 401, "/lights/effect": 404} {
		if w := request(handler, http.MethodGet, path, "", ""); w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
