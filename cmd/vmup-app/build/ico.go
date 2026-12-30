//go:build ignore

// Ico joins square PNGs into a Windows icon, each kept as it is, so that every size
// can have its own drawing: go run ico.go out.ico 16.png 32.png ...
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/png"
	"log"
	"os"
)

func main() {
	if len(os.Args) < 3 {
		log.Fatal("usage: go run ico.go out.ico in.png...")
	}
	if err := write(os.Args[1], os.Args[2:]); err != nil {
		log.Fatal(err)
	}
}

func write(out string, in []string) error {
	var dir, images bytes.Buffer
	put := func(v any) { _ = binary.Write(&dir, binary.LittleEndian, v) } // a Buffer takes everything
	put([]uint16{0, 1, uint16(len(in))})                                  // 1: an icon, not a cursor
	for _, name := range in {
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		c, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if c.Width != c.Height || c.Width > 256 {
			return fmt.Errorf("%s: %dx%d, not a square of 256 at most", name, c.Width, c.Height)
		}
		side := byte(c.Width)         // 256 becomes 0, which is how the format says it
		put([]byte{side, side, 0, 0}) // width, height, no palette, reserved
		put([]uint16{1, 32})          // planes, bits per pixel
		put([]uint32{uint32(len(data)), uint32(6 + 16*len(in) + images.Len())})
		images.Write(data)
	}
	return os.WriteFile(out, append(dir.Bytes(), images.Bytes()...), 0o644)
}
