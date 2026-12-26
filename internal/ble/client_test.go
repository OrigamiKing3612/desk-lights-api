package ble

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/origamiking3612/desk-lights-api/internal/ble/bluetest"
)

const address = "BE:67:00:69:0E:9D"

func TestPackets(t *testing.T) {
	for name, tc := range map[string]struct{ got, want []byte }{
		"on":     {PowerPacket(true), []byte{0x7e, 0x04, 0x04, 0xf0, 0x00, 0x01, 0xff, 0x00, 0xef}},
		"off":    {PowerPacket(false), []byte{0x7e, 0x04, 0x04, 0x00, 0x00, 0x00, 0xff, 0x00, 0xef}},
		"half":   {BrightnessPacket(50), []byte{0x7e, 0x04, 0x01, 0x32, 0x01, 0xff, 0x02, 0x01, 0xef}},
		"purple": {ColorPacket(128, 0, 255), []byte{0x7e, 0x07, 0x05, 0x03, 0x80, 0x00, 0xff, 0x10, 0xef}},
	} {
		if !bytes.Equal(tc.got, tc.want) {
			t.Errorf("%s: % x, want % x", name, tc.got, tc.want)
		}
	}
}

// startBus runs a private D-Bus daemon and returns its address.
func startBus(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	daemon := exec.Command(path, "--session", "--nofork", "--print-address")
	out, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = daemon.Process.Kill(); _ = daemon.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}

func TestClientDiscoversWritesAndReconnects(t *testing.T) {
	bus := startBus(t)
	server, err := dbus.Connect(bus)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()

	client := New("hci0", address)
	client.dial = func() (*dbus.Conn, error) { return dbus.Connect(bus) }
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := client.Write(ctx, PowerPacket(true)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("write without BlueZ: %v", err)
	}

	writes := make(chan []byte, 10)
	fake, err := bluetest.Serve(server, address, "/org/bluez/hci0/dev_BE_67_00_69_0E_9D", func(packet []byte, kind string) {
		if kind != "command" {
			t.Errorf("write type %q", kind)
		}
		writes <- packet
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(packet []byte, connects int) {
		t.Helper()
		if err := client.Write(ctx, packet); err != nil {
			t.Fatal(err)
		}
		if got := <-writes; !bytes.Equal(got, packet) {
			t.Fatalf("packet % x, want % x", got, packet)
		}
		if got := fake.Connects(); got != connects {
			t.Fatalf("%d connects, want %d", got, connects)
		}
		if fake.Scanning() {
			t.Fatal("scan left running")
		}
	}
	send(PowerPacket(true), 1)
	send(ColorPacket(255, 0, 0), 1)
	fake.Disconnect(false)
	send(PowerPacket(false), 2)
	fake.Disconnect(true)
	send(PowerPacket(true), 3)
	client.Close()
	send(PowerPacket(false), 3)
}
