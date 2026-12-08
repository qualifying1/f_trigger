package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RGB is a 24-bit colour.
type RGB struct{ R, G, B uint8 }

func (c RGB) String() string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

// ParseHex parses "#RRGGBB" (the leading # is optional).
func ParseHex(s string) (RGB, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) != 6 {
		return RGB{}, fmt.Errorf("colour %q must be #RRGGBB", s)
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return RGB{}, fmt.Errorf("colour %q must be #RRGGBB", s)
	}
	return RGB{uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// Matches reports whether every channel of c is within tol of target.
func Matches(c, target RGB, tol int) bool {
	return absDiff(c.R, target.R) <= tol && absDiff(c.G, target.G) <= tol && absDiff(c.B, target.B) <= tol
}

// ButtonState is what the watched points currently show.
type ButtonState int

const (
	StateNone ButtonState = iota
	StateGreen
	StateRed
)

func (s ButtonState) String() string {
	switch s {
	case StateGreen:
		return "green"
	case StateRed:
		return "red"
	default:
		return "none"
	}
}

// Classifier decides the button state. A colour only counts when ALL points match it,
// so other green/red things on screen cannot trigger it unless they cover every point.
type Classifier struct {
	Green, Red RGB
	Tolerance  int
}

func (c Classifier) Classify(samples []RGB) ButtonState {
	if len(samples) == 0 {
		return StateNone
	}
	allGreen, allRed := true, true
	for _, s := range samples {
		allGreen = allGreen && Matches(s, c.Green, c.Tolerance)
		allRed = allRed && Matches(s, c.Red, c.Tolerance)
	}
	switch {
	case allGreen:
		return StateGreen
	case allRed:
		return StateRed
	default:
		return StateNone
	}
}

// KeyAction is what the presser wants done to the F key this tick.
type KeyAction int

const (
	KeyNone KeyAction = iota
	KeyDown
	KeyUp
)

// Presser presses F once per green phase, then waits for red before pressing again.
// The game's screen lags behind its input, so the button can still look green after a
// successful press; pressing again in that window would undo the action. Only if the
// button is STILL green after Retry (the press was genuinely missed) does it press again.
// A press is released after Hold, or immediately once the button is no longer green.
type Presser struct {
	Hold, Retry time.Duration
	armed       bool // true until a press is made; set again by seeing red
	down        bool
	lastDown    time.Time
}

func NewPresser(hold, retry time.Duration) *Presser {
	return &Presser{Hold: hold, Retry: retry, armed: true}
}

func (p *Presser) IsDown() bool { return p.down }

func (p *Presser) Step(s ButtonState, now time.Time) KeyAction {
	if p.down {
		if s != StateGreen || now.Sub(p.lastDown) >= p.Hold {
			p.down = false
			return KeyUp
		}
		return KeyNone
	}
	switch s {
	case StateRed:
		p.armed = true
	case StateGreen:
		if p.armed || now.Sub(p.lastDown) >= p.Retry {
			p.armed, p.down, p.lastDown = false, true, now
			return KeyDown
		}
	}
	return KeyNone
}

// Release forces the key up (pause, focus loss, exit). Returns true if a key-up must be sent.
func (p *Presser) Release() bool {
	if !p.down {
		return false
	}
	p.down = false
	return true
}

// Point is a screen coordinate in physical pixels.
type Point struct{ X, Y int }

// Rect is the screen area captured each tick.
type Rect struct{ Left, Top, W, H int }

// CaptureRect returns the smallest rectangle covering a box x box square around every point.
func CaptureRect(points []Point, box int) Rect {
	half := box / 2
	minX, minY, maxX, maxY := points[0].X, points[0].Y, points[0].X, points[0].Y
	for _, p := range points[1:] {
		minX, maxX = min(minX, p.X), max(maxX, p.X)
		minY, maxY = min(minY, p.Y), max(maxY, p.Y)
	}
	return Rect{Left: minX - half, Top: minY - half, W: maxX - minX + box, H: maxY - minY + box}
}

// AverageBox averages a box x box square centred on (cx, cy) in a top-down BGRA buffer.
// cx, cy are relative to the buffer origin.
func AverageBox(bgra []byte, stride, cx, cy, box int) RGB {
	half := box / 2
	var r, g, b int
	for y := cy - half; y < cy-half+box; y++ {
		row := y * stride
		for x := cx - half; x < cx-half+box; x++ {
			i := row + x*4
			b += int(bgra[i])
			g += int(bgra[i+1])
			r += int(bgra[i+2])
		}
	}
	n := box * box
	return RGB{uint8(r / n), uint8(g / n), uint8(b / n)}
}

// SamplePoints reads every configured point out of one captured frame.
func SamplePoints(bgra []byte, rect Rect, points []Point, box int, out []RGB) {
	stride := rect.W * 4
	for i, p := range points {
		out[i] = AverageBox(bgra, stride, p.X-rect.Left, p.Y-rect.Top, box)
	}
}
