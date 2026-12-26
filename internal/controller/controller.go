package controller

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/origamiking3612/desk-lights-api/internal/ble"
)

const (
	checkInterval = 10 * time.Second
	checkTimeout  = 30 * time.Second
)

var ErrBusy = errors.New("controller busy")

type Color struct {
	R uint8 `json:"r"`
	G uint8 `json:"g"`
	B uint8 `json:"b"`
}

// Status holds what was requested. The lights do not report their state.
type Status struct {
	LightsReady             bool       `json:"lightsReady"`
	LastRequestedPower      *string    `json:"lastRequestedPower"`
	LastRequestedColor      *Color     `json:"lastRequestedColor"`
	LastRequestedBrightness *uint8     `json:"lastRequestedBrightness"`
	LastCommandAt           *time.Time `json:"lastCommandAt"`
}

type Lights interface {
	Connect(context.Context) error
	Write(context.Context, []byte) error
}

type Controller struct {
	lights Lights
	log    *slog.Logger
	gate   chan struct{}
	mu     sync.RWMutex
	status Status
}

func New(lights Lights, log *slog.Logger) *Controller {
	return &Controller{
		lights: lights,
		log:    log,
		gate:   make(chan struct{}, 1),
		mu:     sync.RWMutex{},
		status: Status{
			LightsReady:             false,
			LastRequestedPower:      nil,
			LastRequestedColor:      nil,
			LastRequestedBrightness: nil,
			LastCommandAt:           nil,
		},
	}
}

func (c *Controller) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

func (c *Controller) setReady(ready bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.LightsReady = ready
}

func (c *Controller) check(ctx context.Context) error {
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	err := c.lights.Connect(ctx)
	c.setReady(err == nil)
	return err
}

// Run keeps the lights connected so commands do not wait for a new connection.
func (c *Controller) Run(ctx context.Context) {
	last := "not connected yet"
	for {
		message := ""
		err := c.check(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			message = err.Error()
		}
		if message != last {
			if err != nil {
				c.log.Warn("lights unavailable", "error", err)
			} else {
				c.log.Info("lights connected")
			}
			last = message
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(checkInterval):
		}
	}
}

func (c *Controller) Power(ctx context.Context, on bool) error {
	state := "off"
	if on {
		state = "on"
	}
	return c.execute(ctx, "power."+state, ble.PowerPacket(on), func(s *Status) {
		s.LastRequestedPower = &state
	})
}

func (c *Controller) Color(ctx context.Context, color Color) error {
	return c.execute(ctx, "color", ble.ColorPacket(color.R, color.G, color.B), func(s *Status) {
		s.LastRequestedColor = &color
	})
}

// Brightness takes a percentage.
func (c *Controller) Brightness(ctx context.Context, percent uint8) error {
	return c.execute(ctx, "brightness", ble.BrightnessPacket(percent), func(s *Status) {
		s.LastRequestedBrightness = &percent
	})
}

// execute waits its turn, so quick button presses are sent in sequence.
func (c *Controller) execute(ctx context.Context, operation string, packet []byte, sent func(*Status)) error {
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		if !c.Status().LightsReady {
			return ble.ErrUnavailable
		}
		return ErrBusy
	}
	start := time.Now()
	err := c.lights.Write(ctx, packet)
	c.log.Info(
		"lights command",
		"operation", operation,
		"duration", time.Since(start),
		"error", err,
	)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.LightsReady = err == nil
	if err != nil {
		return err
	}
	c.status.LastCommandAt = new(time.Now())
	sent(&c.status)
	return nil
}
