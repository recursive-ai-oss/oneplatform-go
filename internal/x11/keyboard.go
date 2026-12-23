package x11

import "fmt"

// opChangeKeyboardMapping is the core request that rebinds key codes to
// keysyms.
const opChangeKeyboardMapping = 100

// ChangeKeyboardMapping binds count key codes starting at first to keysyms,
// keysymsPerKeycode symbols each (the server's own width, from
// GetKeyboardMapping). len(keysyms) must be count*keysymsPerKeycode.
func (c *Conn) ChangeKeyboardMapping(first KeyCode, keysymsPerKeycode int, keysyms []uint32) error {
	if keysymsPerKeycode <= 0 || keysymsPerKeycode > 255 || len(keysyms)%keysymsPerKeycode != 0 || len(keysyms)/keysymsPerKeycode > 255 {
		return fmt.Errorf("x11: ChangeKeyboardMapping needs a whole number of key codes (%d keysyms of %d each)", len(keysyms), keysymsPerKeycode)
	}
	e := newRequest(c.o, opChangeKeyboardMapping, uint8(len(keysyms)/keysymsPerKeycode))
	e.u8(uint8(first))
	e.u8(uint8(keysymsPerKeycode))
	e.zero(2)
	for _, k := range keysyms {
		e.u32(k)
	}
	return c.send(e)
}
