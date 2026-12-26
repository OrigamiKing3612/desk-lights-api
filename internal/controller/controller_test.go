package controller

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/origamiking3612/desk-lights-api/internal/ble"
)

type fakeLights struct {
	delay  time.Duration
	mu     sync.Mutex
	err    error
	active int
	writes int
	t      *testing.T
}

func (f *fakeLights) result() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fakeLights) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeLights) Connect(context.Context) error { return f.result() }

func (f *fakeLights) Write(context.Context, []byte) error {
	f.active++
	if f.active != 1 {
		f.t.Error("concurrent writes")
	}
	time.Sleep(f.delay)
	f.active--
	f.writes++
	return f.result()
}

func newController(lights Lights) *Controller {
	return New(lights, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestCommandsAreSerialized(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lights := &fakeLights{delay: time.Second, mu: sync.Mutex{}, err: nil, active: 0, writes: 0, t: t}
		control := newController(lights)
		if err := control.check(t.Context()); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- control.Power(t.Context(), true) }()
		synctest.Wait()

		short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if err := control.Power(short, false); !errors.Is(err, ErrBusy) {
			t.Fatalf("command that cannot get its turn: %v", err)
		}
		if err := control.Color(t.Context(), Color{R: 128, G: 0, B: 255}); err != nil {
			t.Fatal(err)
		}
		if err := control.Brightness(t.Context(), 50); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		status := control.Status()
		if lights.writes != 3 || *status.LastRequestedBrightness != 50 || *status.LastRequestedPower != "on" ||
			*status.LastRequestedColor != (Color{R: 128, G: 0, B: 255}) || status.LastCommandAt == nil {
			t.Fatalf("writes %d, status %+v", lights.writes, status)
		}
	})
}

func TestRunRecoversAndFailedCommandsAreNotRecorded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lights := &fakeLights{delay: 0, mu: sync.Mutex{}, err: nil, active: 0, writes: 0, t: t}
		control := newController(lights)
		ctx, cancel := context.WithCancel(t.Context())
		go control.Run(ctx)
		synctest.Wait()
		if !control.Status().LightsReady {
			t.Fatal("not ready")
		}
		lights.fail(ble.ErrWrite)
		if err := control.Power(ctx, true); !errors.Is(err, ble.ErrWrite) {
			t.Fatal(err)
		}
		if status := control.Status(); status.LightsReady || status.LastRequestedPower != nil || status.LastCommandAt != nil {
			t.Fatalf("status %+v", status)
		}
		lights.fail(nil)
		time.Sleep(checkInterval)
		synctest.Wait()
		if !control.Status().LightsReady {
			t.Fatal("did not recover")
		}
		cancel()
		synctest.Wait()
	})
}
