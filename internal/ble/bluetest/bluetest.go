// Package bluetest simulates BlueZ and the lights on a D-Bus connection.
package bluetest

import (
	"errors"
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	adapterPath = dbus.ObjectPath("/org/bluez/hci0")
	charUUID    = "0000fff3-0000-1000-8000-00805f9b34fb"
)

type properties = map[string]dbus.Variant

// BlueZ starts with the adapter off and the lights undiscovered.
type BlueZ struct {
	// OnWrite receives each packet and its write type.
	OnWrite func(packet []byte, kind string)

	address    string
	devicePath dbus.ObjectPath
	mu         sync.Mutex
	powered    bool
	scanning   bool
	found      bool
	connected  bool
	connects   int
}

// Serve claims org.bluez on conn.
func Serve(conn *dbus.Conn, address string, devicePath dbus.ObjectPath, onWrite func([]byte, string)) (*BlueZ, error) {
	b := &BlueZ{
		OnWrite:    onWrite,
		address:    address,
		devicePath: devicePath,
		mu:         sync.Mutex{},
		powered:    false,
		scanning:   false,
		found:      false,
		connected:  false,
		connects:   0,
	}
	charPath := devicePath + "/service0004/char0008"
	for _, export := range []struct {
		methods map[string]any
		path    dbus.ObjectPath
		iface   string
	}{
		{map[string]any{"GetManagedObjects": b.objects}, "/", "org.freedesktop.DBus.ObjectManager"},
		{map[string]any{"Set": b.set}, adapterPath, "org.freedesktop.DBus.Properties"},
		{map[string]any{
			"SetDiscoveryFilter": func(properties) *dbus.Error { return nil },
			"StartDiscovery":     b.startDiscovery,
			"StopDiscovery":      b.stopDiscovery,
		}, adapterPath, "org.bluez.Adapter1"},
		{map[string]any{"Connect": b.connect}, devicePath, "org.bluez.Device1"},
		{map[string]any{"WriteValue": b.write}, charPath, "org.bluez.GattCharacteristic1"},
	} {
		if err := conn.ExportMethodTable(export.methods, export.path, export.iface); err != nil {
			return nil, err
		}
	}
	reply, err := conn.RequestName("org.bluez", dbus.NameFlagDoNotQueue)
	if err != nil {
		return nil, err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return nil, errors.New("org.bluez is already owned")
	}
	return b, nil
}

// Disconnect drops the link. With forget, BlueZ also removes the device.
func (b *BlueZ) Disconnect(forget bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.connected = false
	if forget {
		b.found = false
	}
}

func (b *BlueZ) Connects() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connects
}

func (b *BlueZ) Scanning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scanning
}

func (b *BlueZ) objects() (map[dbus.ObjectPath]map[string]properties, *dbus.Error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	objs := map[dbus.ObjectPath]map[string]properties{
		adapterPath: {"org.bluez.Adapter1": {"Powered": dbus.MakeVariant(b.powered)}},
	}
	if b.found {
		objs[b.devicePath] = map[string]properties{"org.bluez.Device1": {
			"Address":          dbus.MakeVariant(b.address),
			"Connected":        dbus.MakeVariant(b.connected),
			"ServicesResolved": dbus.MakeVariant(b.connected),
		}}
	}
	if b.connected {
		objs[b.devicePath+"/service0004/char0008"] = map[string]properties{
			"org.bluez.GattCharacteristic1": {"UUID": dbus.MakeVariant(charUUID)},
		}
	}
	return objs, nil
}

func (b *BlueZ) set(_, name string, value dbus.Variant) *dbus.Error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if name == "Powered" {
		b.powered, _ = value.Value().(bool)
	}
	return nil
}

func (b *BlueZ) startDiscovery() *dbus.Error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.powered {
		return dbus.NewError("org.bluez.Error.NotReady", nil)
	}
	b.scanning, b.found = true, true
	return nil
}

func (b *BlueZ) stopDiscovery() *dbus.Error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.scanning = false
	return nil
}

func (b *BlueZ) connect() *dbus.Error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.found || b.scanning {
		return dbus.NewError("org.bluez.Error.Failed", nil)
	}
	b.connected = true
	b.connects++
	return nil
}

func (b *BlueZ) write(packet []byte, options properties) *dbus.Error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.connected {
		return dbus.NewError("org.bluez.Error.Failed", nil)
	}
	kind, _ := options["type"].Value().(string)
	b.OnWrite(packet, kind)
	return nil
}
