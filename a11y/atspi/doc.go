// Package atspi serves an accessibility tree to screen readers over AT-SPI2,
// the accessibility protocol of Linux desktops.
//
// [Attach] connects to the session's accessibility bus (found by asking
// org.a11y.Bus on the session bus for its address), exports an application
// object, a frame for the window and one accessible object per node of the
// [a11y.Provider], and registers the application with the AT-SPI registry
// through org.a11y.atspi.Socket.Embed. Nodes are exported when a client first
// reaches them, so an application nobody inspects exports nothing.
//
// Each node answers org.a11y.atspi.Accessible and Component, and Action,
// Value, Text and EditableText where the node has actions, a numeric value or
// text. Roles and states follow the AT-SPI2 Role and StateType enumerations
// and the role mapping of WAI-ARIA Core-AAM 1.2. [Bridge.Notify] raises the
// events screen readers subscribe to: object:state-changed,
// object:property-change, object:children-changed, focus, text selection and
// announcement.
//
// The bridge registers only while the desktop says assistive technology is
// wanted (org.a11y.Status IsEnabled or ScreenReaderEnabled on the session
// bus) and follows that flag as it changes.
package atspi
