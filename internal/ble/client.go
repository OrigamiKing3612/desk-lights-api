// Package ble controls the lights through BlueZ's D-Bus API.
package ble

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	service       = "org.bluez"
	adapterIface  = "org.bluez.Adapter1"
	deviceIface   = "org.bluez.Device1"
	charIface     = "org.bluez.GattCharacteristic1"
	propsSet      = "org.freedesktop.DBus.Properties.Set"
	writeCharUUID = "0000fff3-0000-1000-8000-00805f9b34fb"

	scanTime     = 15 * time.Second
	pollInterval = 250 * time.Millisecond
)

var (
	// ErrUnavailable means nothing was sent because the lights are unreachable.
	ErrUnavailable = errors.New("lights unavailable")
	// ErrWrite means BlueZ did not confirm that it sent the packet.
	ErrWrite = errors.New("bluetooth write failed")
)

type objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// Client is not safe for concurrent use. The controller serializes calls.
type Client struct {
	dial    func() (*dbus.Conn, error)
	adapter dbus.ObjectPath
	address string
	conn    *dbus.Conn
}

func New(adapter, address string) *Client {
	return &Client{
		dial:    func() (*dbus.Conn, error) { return dbus.ConnectSystemBus() },
		adapter: dbus.ObjectPath("/org/bluez/" + adapter),
		address: address,
		conn:    nil,
	}
}

func (c *Client) Close() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

// Connect finds and connects to the lights if they are not already connected.
func (c *Client) Connect(ctx context.Context) error {
	_, err := c.connect(ctx)
	return err
}

// Write sends a packet without a response, connecting first if needed.
func (c *Client) Write(ctx context.Context, packet []byte) error {
	char, err := c.connect(ctx)
	if err != nil {
		return err
	}
	options := map[string]dbus.Variant{"type": dbus.MakeVariant("command")}
	if err := c.call(ctx, char, charIface+".WriteValue", packet, options); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

func (c *Client) connect(ctx context.Context) (dbus.ObjectPath, error) {
	char, err := c.open(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return char, nil
}

// open returns the path of the write characteristic on a connected device.
func (c *Client) open(ctx context.Context) (dbus.ObjectPath, error) {
	if c.conn == nil || !c.conn.Connected() {
		c.Close()
		conn, err := c.dial()
		if err != nil {
			return "", fmt.Errorf("connect to D-Bus: %w", err)
		}
		c.conn = conn
	}
	objs, err := c.objects(ctx)
	if err != nil {
		return "", err
	}
	adapter, ok := objs[c.adapter][adapterIface]
	if !ok {
		return "", fmt.Errorf("bluetooth adapter %s not found", c.adapter)
	}
	if !property[bool](adapter, "Powered") {
		if err := c.call(ctx, c.adapter, propsSet, adapterIface, "Powered", dbus.MakeVariant(true)); err != nil {
			return "", fmt.Errorf("power on adapter: %w", err)
		}
	}
	device, ok := c.device(objs)
	if !ok {
		if device, err = c.scan(ctx); err != nil {
			return "", err
		}
	}
	if !property[bool](objs[device][deviceIface], "Connected") {
		if err := c.call(ctx, device, deviceIface+".Connect"); err != nil {
			return "", fmt.Errorf("connect to lights: %w", err)
		}
	}
	return c.characteristic(ctx, device)
}

// scan discovers the lights. BlueZ forgets unpaired devices after a while.
func (c *Client) scan(ctx context.Context) (dbus.ObjectPath, error) {
	filter := map[string]dbus.Variant{"Transport": dbus.MakeVariant("le")}
	if err := c.call(ctx, c.adapter, adapterIface+".SetDiscoveryFilter", filter); err != nil {
		return "", fmt.Errorf("set scan filter: %w", err)
	}
	if err := c.call(ctx, c.adapter, adapterIface+".StartDiscovery"); err != nil {
		return "", fmt.Errorf("start scan: %w", err)
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = c.call(stop, c.adapter, adapterIface+".StopDiscovery")
	}()
	ctx, cancel := context.WithTimeout(ctx, scanTime)
	defer cancel()
	for {
		objs, err := c.objects(ctx)
		if err != nil {
			return "", err
		}
		if device, ok := c.device(objs); ok {
			return device, nil
		}
		if err := wait(ctx); err != nil {
			return "", fmt.Errorf("lights %s not found: %w", c.address, err)
		}
	}
}

// characteristic waits for service discovery to finish on a connected device.
func (c *Client) characteristic(ctx context.Context, device dbus.ObjectPath) (dbus.ObjectPath, error) {
	for {
		objs, err := c.objects(ctx)
		if err != nil {
			return "", err
		}
		state := objs[device][deviceIface]
		if !property[bool](state, "Connected") {
			return "", errors.New("lights disconnected")
		}
		if property[bool](state, "ServicesResolved") {
			for path, ifaces := range objs {
				uuid := property[string](ifaces[charIface], "UUID")
				if strings.HasPrefix(string(path), string(device)+"/") && strings.EqualFold(uuid, writeCharUUID) {
					return path, nil
				}
			}
			return "", errors.New("write characteristic not found")
		}
		if err := wait(ctx); err != nil {
			return "", fmt.Errorf("resolve services: %w", err)
		}
	}
}

func (c *Client) device(objs objects) (dbus.ObjectPath, bool) {
	for path, ifaces := range objs {
		device, ok := ifaces[deviceIface]
		if ok && strings.HasPrefix(string(path), string(c.adapter)+"/") &&
			strings.EqualFold(property[string](device, "Address"), c.address) {
			return path, true
		}
	}
	return "", false
}

func (c *Client) objects(ctx context.Context) (objects, error) {
	var objs objects
	err := c.conn.Object(service, "/").
		CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs)
	if err != nil {
		return nil, fmt.Errorf("read BlueZ objects: %w", err)
	}
	return objs, nil
}

func (c *Client) call(ctx context.Context, path dbus.ObjectPath, method string, args ...any) error {
	return c.conn.Object(service, path).CallWithContext(ctx, method, 0, args...).Err
}

func property[T any](props map[string]dbus.Variant, name string) T {
	value, _ := props[name].Value().(T)
	return value
}

func wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(pollInterval):
		return nil
	}
}
