package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/origamiking3612/desk-lights-api/internal/ble"
	"github.com/origamiking3612/desk-lights-api/internal/controller"
	"golang.org/x/time/rate"
)

type Control interface {
	Power(context.Context, bool) error
	Color(context.Context, controller.Color) error
	Brightness(context.Context, uint8) error
	Status() controller.Status
}

type API struct {
	control      Control
	token        [32]byte
	timeout      time.Duration
	authLimit    *rate.Limiter
	commandLimit *rate.Limiter
}

func New(control Control, token string, timeout time.Duration) http.Handler {
	a := &API{
		control:      control,
		token:        sha256.Sum256([]byte(token)),
		timeout:      timeout,
		authLimit:    rate.NewLimiter(10, 20),
		commandLimit: rate.NewLimiter(5, 5),
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 1024)
			next.ServeHTTP(w, r)
		})
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "not_found", "Not found")
	})
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !a.control.Status().LightsReady {
			fail(w, http.StatusServiceUnavailable, "lights_unavailable", "Lights unavailable")
			return
		}
		write(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	r.Group(func(r chi.Router) {
		r.Use(a.auth)
		r.Get("/status", func(w http.ResponseWriter, r *http.Request) {
			write(w, http.StatusOK, a.control.Status())
		})
		r.Post("/lights/on", a.power(true))
		r.Post("/lights/off", a.power(false))
		r.Post("/lights/color", a.color)
		r.Post("/lights/brightness", a.brightness)
	})
	return r
}

func (a *API) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.authLimit.Allow() {
			w.Header().Set("Retry-After", "1")
			fail(w, http.StatusTooManyRequests, "rate_limited", "Too many requests")
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		candidate := sha256.Sum256([]byte(token))
		if !ok || subtle.ConstantTimeCompare(candidate[:], a.token[:]) != 1 {
			fail(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	write(w, status, map[string]string{"code": code, "message": message})
}

func (a *API) power(on bool) http.HandlerFunc {
	operation := "power.off"
	if on {
		operation = "power.on"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		a.command(w, r, map[string]any{
			"command":  operation,
			"result":   "sent",
			"verified": false,
		}, func(ctx context.Context) error {
			return a.control.Power(ctx, on)
		})
	}
}

// decode reads a body holding exactly one JSON value with no unknown fields.
func decode(r *http.Request, body any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(body); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after JSON body")
	}
	return nil
}

func (a *API) brightness(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Brightness uint8 `json:"brightness"`
	}
	if err := decode(r, &body); err != nil || body.Brightness < 1 || body.Brightness > 100 {
		fail(w, http.StatusBadRequest, "invalid_brightness", "Body must be JSON with brightness from 1 to 100")
		return
	}
	a.command(w, r, map[string]any{
		"command":             "brightness",
		"requestedBrightness": body.Brightness,
		"result":              "sent",
		"verified":            false,
	}, func(ctx context.Context) error {
		return a.control.Brightness(ctx, body.Brightness)
	})
}

func (a *API) color(w http.ResponseWriter, r *http.Request) {
	var body struct {
		R *uint8 `json:"r"`
		G *uint8 `json:"g"`
		B *uint8 `json:"b"`
	}
	if err := decode(r, &body); err != nil || body.R == nil || body.G == nil || body.B == nil {
		fail(w, http.StatusBadRequest, "invalid_color", "Body must be JSON with r, g, and b from 0 to 255")
		return
	}
	color := controller.Color{R: *body.R, G: *body.G, B: *body.B}
	a.command(w, r, map[string]any{
		"command":        "color",
		"requestedColor": color,
		"result":         "sent",
		"verified":       false,
	}, func(ctx context.Context) error {
		return a.control.Color(ctx, color)
	})
}

func (a *API) command(w http.ResponseWriter, r *http.Request, response any, send func(context.Context) error) {
	if !a.commandLimit.Allow() {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "rate_limited", "Too many commands")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.timeout)
	defer cancel()
	err := send(ctx)
	switch {
	case err == nil:
		write(w, http.StatusOK, response)
	case errors.Is(err, controller.ErrBusy):
		fail(w, http.StatusTooManyRequests, "controller_busy", "Lights controller is busy")
	case errors.Is(err, ble.ErrUnavailable):
		fail(w, http.StatusServiceUnavailable, "lights_unavailable", "Lights unavailable")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		fail(w, http.StatusGatewayTimeout, "command_timeout", "Lights command timed out; outcome may be unknown")
	default:
		fail(w, http.StatusBadGateway, "transmission_failed", "Bluetooth transmission failed")
	}
}
