package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pGetDC                         = user32.NewProc("GetDC")
	pReleaseDC                     = user32.NewProc("ReleaseDC")
	pSendInput                     = user32.NewProc("SendInput")
	pGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	pGetWindowTextW                = user32.NewProc("GetWindowTextW")
	pGetCursorPos                  = user32.NewProc("GetCursorPos")
	pRegisterHotKey                = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey              = user32.NewProc("UnregisterHotKey")
	pPeekMessageW                  = user32.NewProc("PeekMessageW")
	pMessageBeep                   = user32.NewProc("MessageBeep")

	pCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	pSelectObject       = gdi32.NewProc("SelectObject")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pBitBlt             = gdi32.NewProc("BitBlt")
	pGdiFlush           = gdi32.NewProc("GdiFlush")

	pGetCurrentProcess = kernel32.NewProc("GetCurrentProcess")
	pSetPriorityClass  = kernel32.NewProc("SetPriorityClass")
	pSetConsoleTitleW  = kernel32.NewProc("SetConsoleTitleW")
)

const (
	dpiAwarenessPerMonitorV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
	errorAccessDenied        = syscall.Errno(5)
	belowNormalPriority      = 0x00004000
	srcCopy                  = 0x00CC0020
	wmHotkey                 = 0x0312
	pmRemove                 = 0x0001
	vkF8                     = 0x77
	vkF9                     = 0x78
	vkF10                    = 0x79
	modNoRepeat              = 0x4000
)

// InitProcess: physical-pixel coordinates and low priority so the game always wins CPU contention.
func InitProcess() error {
	if err := pSetProcessDpiAwarenessContext.Find(); err != nil {
		return fmt.Errorf("Windows 10 (1703) or newer is required: %w", err)
	}
	if r, _, err := pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2); r == 0 && !errors.Is(err, errorAccessDenied) {
		return fmt.Errorf("SetProcessDpiAwarenessContext: %w", err)
	}
	h, _, _ := pGetCurrentProcess.Call()
	if r, _, err := pSetPriorityClass.Call(h, belowNormalPriority); r == 0 {
		return fmt.Errorf("SetPriorityClass: %w", err)
	}
	title, _ := syscall.UTF16PtrFromString("F Trigger")
	pSetConsoleTitleW.Call(uintptr(unsafe.Pointer(title)))
	return nil
}

// ---------- Screen capture ----------

type bitmapInfo struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
	Colors        [4]byte
}

// Capturer copies one fixed screen rectangle into a reused BGRA buffer (no per-frame allocation).
type Capturer struct {
	rect            Rect
	screenDC, memDC uintptr
	bmp, oldBmp     uintptr
	pixels          []byte
}

func NewCapturer(r Rect) (*Capturer, error) {
	c := &Capturer{rect: r}
	var err error
	if c.screenDC, _, err = pGetDC.Call(0); c.screenDC == 0 {
		return nil, fmt.Errorf("GetDC: %w", err)
	}
	if c.memDC, _, err = pCreateCompatibleDC.Call(c.screenDC); c.memDC == 0 {
		c.Close()
		return nil, fmt.Errorf("CreateCompatibleDC: %w", err)
	}
	bi := bitmapInfo{Width: int32(r.W), Height: -int32(r.H), Planes: 1, BitCount: 32}
	bi.Size = 40
	var bits unsafe.Pointer
	if c.bmp, _, err = pCreateDIBSection.Call(c.memDC, uintptr(unsafe.Pointer(&bi)), 0,
		uintptr(unsafe.Pointer(&bits)), 0, 0); c.bmp == 0 {
		c.Close()
		return nil, fmt.Errorf("CreateDIBSection: %w", err)
	}
	c.oldBmp, _, _ = pSelectObject.Call(c.memDC, c.bmp)
	c.pixels = unsafe.Slice((*byte)(bits), r.W*r.H*4)
	return c, nil
}

// Grab copies the screen rectangle; the returned slice is overwritten by the next Grab.
func (c *Capturer) Grab() ([]byte, error) {
	r := c.rect
	if ok, _, err := pBitBlt.Call(c.memDC, 0, 0, uintptr(r.W), uintptr(r.H),
		c.screenDC, uintptr(r.Left), uintptr(r.Top), srcCopy); ok == 0 {
		return nil, fmt.Errorf("BitBlt: %w", err)
	}
	pGdiFlush.Call()
	return c.pixels, nil
}

func (c *Capturer) Close() {
	if c.oldBmp != 0 {
		pSelectObject.Call(c.memDC, c.oldBmp)
	}
	if c.bmp != 0 {
		pDeleteObject.Call(c.bmp)
	}
	if c.memDC != 0 {
		pDeleteDC.Call(c.memDC)
	}
	if c.screenDC != 0 {
		pReleaseDC.Call(0, c.screenDC)
	}
}

func CursorPos() (Point, error) {
	var p struct{ X, Y int32 }
	if r, _, err := pGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); r == 0 {
		return Point{}, fmt.Errorf("GetCursorPos: %w", err)
	}
	return Point{int(p.X), int(p.Y)}, nil
}

// ---------- Keyboard input ----------

// keyboardInput mirrors INPUT{type=INPUT_KEYBOARD, ki} on 64-bit Windows (40 bytes).
type keyboardInput struct {
	Type      uint32
	_         uint32
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
	_         [8]byte
}

const (
	inputKeyboard  = 1
	keyeventfKeyUp = 0x0002
	vkF            = 0x46
	scancodeF      = 0x21
)

// SendF sends F down or up carrying BOTH the virtual-key code and the hardware scancode,
// so games reading window messages, raw input or DirectInput all see a real F key.
func SendF(up bool) error {
	in := keyboardInput{Type: inputKeyboard, Vk: vkF, Scan: scancodeF}
	if up {
		in.Flags = keyeventfKeyUp
	}
	if n, _, err := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n != 1 {
		return fmt.Errorf("SendInput: %w (if the game runs as administrator, run this as administrator too)", err)
	}
	return nil
}

// ---------- Foreground window ----------

// ForegroundWatcher re-reads the window title only when the foreground window changes.
type ForegroundWatcher struct {
	hwnd  uintptr
	title string
	buf   [512]uint16
}

func (f *ForegroundWatcher) Title() string {
	h, _, _ := pGetForegroundWindow.Call()
	if h != f.hwnd {
		f.hwnd = h
		n, _, _ := pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&f.buf[0])), uintptr(len(f.buf)))
		f.title = syscall.UTF16ToString(f.buf[:n])
	}
	return f.title
}

func (f *ForegroundWatcher) Contains(sub string) bool {
	return strings.Contains(strings.ToLower(f.Title()), strings.ToLower(sub))
}

// ---------- Global hotkeys ----------

// HotkeySet owns global hotkeys bound to the calling OS thread (main locks its thread).
type HotkeySet struct {
	ids     []uintptr
	pressed []uintptr
}

func (h *HotkeySet) Register(id, vk uintptr, name string) error {
	if r, _, err := pRegisterHotKey.Call(0, id, modNoRepeat, vk); r == 0 {
		return fmt.Errorf("could not register %s as a hotkey (another app may own it): %w", name, err)
	}
	h.ids = append(h.ids, id)
	return nil
}

type winMsg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       struct{ X, Y int32 }
	LPrivate uint32
}

// Poll drains pending hotkey messages and returns the ids pressed since the last call.
func (h *HotkeySet) Poll() []uintptr {
	h.pressed = h.pressed[:0]
	var m winMsg
	for {
		r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, wmHotkey, wmHotkey, pmRemove)
		if r == 0 {
			return h.pressed
		}
		for _, id := range h.ids {
			if m.WParam == id {
				h.pressed = append(h.pressed, id)
			}
		}
	}
}

func (h *HotkeySet) Close() {
	for _, id := range h.ids {
		pUnregisterHotKey.Call(0, id)
	}
	h.Poll() // discard leftovers so they cannot leak into the next mode
	h.ids = nil
}

func Beep() { pMessageBeep.Call(0xFFFFFFFF) }
