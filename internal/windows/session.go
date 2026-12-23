package windows

// session follows the two messages that end a Windows session
// (https://learn.microsoft.com/windows/win32/shutdown/wm-queryendsession and
// .../wm-endsession). Every top-level window gets both; the program hears of
// each once.
type session struct{ asked, over bool }

// query notes WM_QUERYENDSESSION and reports whether to announce it.
func (s *session) query() (announce bool) {
	announce = !s.asked && !s.over
	s.asked = true
	return announce
}

// end notes WM_ENDSESSION. ending is its wParam: false means the session goes
// on after all, so that the next request is announced again. quit is true once,
// when the session really ends.
func (s *session) end(ending bool) (quit bool) {
	if !ending {
		s.asked = false
		return false
	}
	quit = !s.over
	s.over = true
	return quit
}
