package ble

// PowerPacket returns the verified power command.
func PowerPacket(on bool) []byte {
	if on {
		return []byte{0x7e, 0x04, 0x04, 0xf0, 0x00, 0x01, 0xff, 0x00, 0xef}
	}
	return []byte{0x7e, 0x04, 0x04, 0x00, 0x00, 0x00, 0xff, 0x00, 0xef}
}

// BrightnessPacket takes a percentage. It comes from the ELK-BLEDOM profile in
// github.com/dave-code-ruiz/elkbledom and has not been verified on the lights.
func BrightnessPacket(percent uint8) []byte {
	return []byte{0x7e, 0x04, 0x01, percent, 0x01, 0xff, 0x02, 0x01, 0xef}
}

// ColorPacket returns the RGB command. Only red has been verified on the lights.
func ColorPacket(r, g, b uint8) []byte {
	return []byte{0x7e, 0x07, 0x05, 0x03, r, g, b, 0x10, 0xef}
}
