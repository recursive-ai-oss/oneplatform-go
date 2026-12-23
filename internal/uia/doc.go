// Package uia serves an application's accessibility tree to Windows through
// UI Automation, so Narrator and other UI Automation clients read and drive
// it. On other systems the package is empty.
//
// The window's root node becomes the window's UI Automation root: a server-side
// provider answers WM_GETOBJECT with UiaReturnRawElementProvider and merges
// with the window's own provider through its host provider, and the node's
// children become the window's children. Each node is a COM object
// implementing IRawElementProviderSimple and Fragment (the root also
// FragmentRoot) with the patterns the node's role, states and actions call
// for: Invoke, Toggle, Value, RangeValue, SelectionItem and ExpandCollapse,
// Grid and Table on a table, GridItem and TableItem on its cells, and Text on
// an editable text field (without per-character rectangles or text attributes
// other than IsReadOnly).
// Roles map to ControlTypes, landmark types and localized control types as
// WAI-ARIA Core-AAM 1.2's UI Automation column gives them. Bounding
// rectangles are in physical screen pixels.
//
// # Object lifetime
//
// Everything the system holds a pointer to lives in memory the system
// allocated, never in Go memory: a block of interface slots per object, method
// tables built once, and call stubs. A slot is integers only (method table,
// object key, interface kind); the Go side finds its object from the key in
// a table it owns, so a Go object stays reachable exactly as long as the
// system's reference count on its COM object is above zero, and is dropped
// when the count reaches zero. Method entry points are runtime callbacks made
// once for the process and shared by every object. Methods are called from
// threads UI Automation owns, so a [a11y.Provider] must be safe for
// concurrent use, as its documentation already requires.
//
// Events are raised from one goroutine locked to its own COM thread, in the
// order of the application's notifications.
package uia
