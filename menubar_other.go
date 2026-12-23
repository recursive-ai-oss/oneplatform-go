//go:build !linux || android

package oneplatform

import "recursiveai.org/go/oneplatform/menu"

type globalBar struct{}

func (w *Window) probeGlobalMenu() error             { return ErrUnsupported }
func (w *Window) dropGlobalMenu()                    {}
func (w *Window) globalMenu() []menu.Menu            { return nil }
func (w *Window) chooseGlobalMenuItem([]string) bool { return false }

func (w *Window) setGlobalMenu(menus []menu.Menu) error {
	if len(menus) == 0 {
		return nil
	}
	return ErrUnsupported
}
