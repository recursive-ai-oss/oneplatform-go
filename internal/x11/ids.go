package x11

// Resource identifiers. They are distinct types so a Window cannot be passed
// where a Pixmap is wanted; Drawable accepts either through the Drawable method.
type (
	// Window is a window id.
	Window uint32
	// Pixmap is a pixmap id.
	Pixmap uint32
	// Drawable is a window or pixmap id.
	Drawable uint32
	// GC is a graphics context id.
	GC uint32
	// Colormap is a colormap id.
	Colormap uint32
	// Cursor is a cursor id.
	Cursor uint32
	// Atom is an interned string id.
	Atom uint32
	// VisualID identifies a visual.
	VisualID uint32
	// Timestamp is a server time in milliseconds; CurrentTime (0) means now.
	Timestamp uint32
	// KeyCode is a keyboard key code in the server's range (Setup.MinKeycode..MaxKeycode).
	KeyCode uint8
)

// Drawable returns the window as a Drawable.
func (w Window) Drawable() Drawable { return Drawable(w) }

// Drawable returns the pixmap as a Drawable.
func (p Pixmap) Drawable() Drawable { return Drawable(p) }

// None is the zero resource id, used for "no window", "no pixmap" and so on.
const None = 0

// CurrentTime asks the server to use its own time.
const CurrentTime Timestamp = 0

// Predefined atoms (protocol appendix: predefined atoms).
const (
	AtomPrimary         Atom = 1
	AtomSecondary       Atom = 2
	AtomArc             Atom = 3
	AtomAtom            Atom = 4
	AtomBitmap          Atom = 5
	AtomCardinal        Atom = 6
	AtomColormap        Atom = 7
	AtomCursor          Atom = 8
	AtomCutBuffer0      Atom = 9
	AtomDrawable        Atom = 17
	AtomFont            Atom = 18
	AtomInteger         Atom = 19
	AtomPixmap          Atom = 20
	AtomPoint           Atom = 21
	AtomRectangle       Atom = 22
	AtomResourceManager Atom = 23
	AtomString          Atom = 31
	AtomVisualID        Atom = 32
	AtomWindow          Atom = 33
	AtomWMCommand       Atom = 34
	AtomWMHints         Atom = 35
	AtomWMClientMachine Atom = 36
	AtomWMIconName      Atom = 37
	AtomWMName          Atom = 39
	AtomWMNormalHints   Atom = 40
	AtomWMSizeHints     Atom = 41
	AtomWMClass         Atom = 67
	AtomWMTransientFor  Atom = 68
)

// Event masks for CreateWindow, ChangeWindowAttributes and SendEvent.
const (
	MaskKeyPress             uint32 = 1 << 0
	MaskKeyRelease           uint32 = 1 << 1
	MaskButtonPress          uint32 = 1 << 2
	MaskButtonRelease        uint32 = 1 << 3
	MaskEnterWindow          uint32 = 1 << 4
	MaskLeaveWindow          uint32 = 1 << 5
	MaskPointerMotion        uint32 = 1 << 6
	MaskPointerMotionHint    uint32 = 1 << 7
	MaskButton1Motion        uint32 = 1 << 8
	MaskButton2Motion        uint32 = 1 << 9
	MaskButton3Motion        uint32 = 1 << 10
	MaskButton4Motion        uint32 = 1 << 11
	MaskButton5Motion        uint32 = 1 << 12
	MaskButtonMotion         uint32 = 1 << 13
	MaskKeymapState          uint32 = 1 << 14
	MaskExposure             uint32 = 1 << 15
	MaskVisibilityChange     uint32 = 1 << 16
	MaskStructureNotify      uint32 = 1 << 17
	MaskResizeRedirect       uint32 = 1 << 18
	MaskSubstructureNotify   uint32 = 1 << 19
	MaskSubstructureRedirect uint32 = 1 << 20
	MaskFocusChange          uint32 = 1 << 21
	MaskPropertyChange       uint32 = 1 << 22
	MaskColormapChange       uint32 = 1 << 23
	MaskOwnerGrabButton      uint32 = 1 << 24
)

// Window attribute mask bits (CreateWindow, ChangeWindowAttributes).
const (
	CWBackPixmap       uint32 = 1 << 0
	CWBackPixel        uint32 = 1 << 1
	CWBorderPixmap     uint32 = 1 << 2
	CWBorderPixel      uint32 = 1 << 3
	CWBitGravity       uint32 = 1 << 4
	CWWinGravity       uint32 = 1 << 5
	CWBackingStore     uint32 = 1 << 6
	CWBackingPlanes    uint32 = 1 << 7
	CWBackingPixel     uint32 = 1 << 8
	CWOverrideRedirect uint32 = 1 << 9
	CWSaveUnder        uint32 = 1 << 10
	CWEventMask        uint32 = 1 << 11
	CWDontPropagate    uint32 = 1 << 12
	CWColormap         uint32 = 1 << 13
	CWCursor           uint32 = 1 << 14
)

// Window configuration mask bits (ConfigureWindow).
const (
	ConfigX           uint16 = 1 << 0
	ConfigY           uint16 = 1 << 1
	ConfigWidth       uint16 = 1 << 2
	ConfigHeight      uint16 = 1 << 3
	ConfigBorderWidth uint16 = 1 << 4
	ConfigSibling     uint16 = 1 << 5
	ConfigStackMode   uint16 = 1 << 6
)

// Window classes.
const (
	CopyFromParent uint16 = 0
	InputOutput    uint16 = 1
	InputOnly      uint16 = 2
)

// Property change modes.
const (
	PropModeReplace uint8 = 0
	PropModePrepend uint8 = 1
	PropModeAppend  uint8 = 2
)

// Image formats for PutImage and GetImage.
const (
	ImageBitmap   uint8 = 0
	ImageXYPixmap uint8 = 1
	ImageZPixmap  uint8 = 2
)

// Graphics context mask bits (CreateGC, ChangeGC).
const (
	GCFunction           uint32 = 1 << 0
	GCPlaneMask          uint32 = 1 << 1
	GCForeground         uint32 = 1 << 2
	GCBackground         uint32 = 1 << 3
	GCLineWidth          uint32 = 1 << 4
	GCLineStyle          uint32 = 1 << 5
	GCCapStyle           uint32 = 1 << 6
	GCJoinStyle          uint32 = 1 << 7
	GCFillStyle          uint32 = 1 << 8
	GCFillRule           uint32 = 1 << 9
	GCTile               uint32 = 1 << 10
	GCStipple            uint32 = 1 << 11
	GCTileStippleXOrigin uint32 = 1 << 12
	GCTileStippleYOrigin uint32 = 1 << 13
	GCFont               uint32 = 1 << 14
	GCSubwindowMode      uint32 = 1 << 15
	GCGraphicsExposures  uint32 = 1 << 16
	GCClipXOrigin        uint32 = 1 << 17
	GCClipYOrigin        uint32 = 1 << 18
	GCClipMask           uint32 = 1 << 19
	GCDashOffset         uint32 = 1 << 20
	GCDashList           uint32 = 1 << 21
	GCArcMode            uint32 = 1 << 22
)

// Key and button state bits in events (modifier mask and pointer buttons).
const (
	StateShift   uint16 = 1 << 0
	StateLock    uint16 = 1 << 1
	StateControl uint16 = 1 << 2
	StateMod1    uint16 = 1 << 3
	StateMod2    uint16 = 1 << 4
	StateMod3    uint16 = 1 << 5
	StateMod4    uint16 = 1 << 6
	StateMod5    uint16 = 1 << 7
	StateButton1 uint16 = 1 << 8
	StateButton2 uint16 = 1 << 9
	StateButton3 uint16 = 1 << 10
	StateButton4 uint16 = 1 << 11
	StateButton5 uint16 = 1 << 12
)

// Window map states from GetWindowAttributes.
const (
	MapUnmapped   uint8 = 0
	MapUnviewable uint8 = 1
	MapViewable   uint8 = 2
)

// Input focus revert modes.
const (
	RevertToNone        uint8 = 0
	RevertToPointerRoot uint8 = 1
	RevertToParent      uint8 = 2
)

// Core request opcodes.
const (
	opCreateWindow           = 1
	opChangeWindowAttributes = 2
	opGetWindowAttributes    = 3
	opDestroyWindow          = 4
	opReparentWindow         = 7
	opMapWindow              = 8
	opUnmapWindow            = 10
	opConfigureWindow        = 12
	opGetGeometry            = 14
	opQueryTree              = 15
	opInternAtom             = 16
	opGetAtomName            = 17
	opChangeProperty         = 18
	opDeleteProperty         = 19
	opGetProperty            = 20
	opListProperties         = 21
	opSetSelectionOwner      = 22
	opGetSelectionOwner      = 23
	opConvertSelection       = 24
	opSendEvent              = 25
	opGrabPointer            = 26
	opUngrabPointer          = 27
	opGrabKeyboard           = 31
	opUngrabKeyboard         = 32
	opQueryPointer           = 38
	opTranslateCoordinates   = 40
	opWarpPointer            = 41
	opSetInputFocus          = 42
	opGetInputFocus          = 43
	opCreatePixmap           = 53
	opFreePixmap             = 54
	opCreateGC               = 55
	opChangeGC               = 56
	opFreeGC                 = 60
	opClearArea              = 61
	opCopyArea               = 62
	opPolyFillRectangle      = 70
	opPutImage               = 72
	opGetImage               = 73
	opCreateColormap         = 78
	opFreeColormap           = 79
	opFreeCursor             = 95
	opQueryExtension         = 98
	opListExtensions         = 99
	opGetKeyboardMapping     = 101
	opBell                   = 104
	opGetModifierMapping     = 119
	opNoOperation            = 127
)
